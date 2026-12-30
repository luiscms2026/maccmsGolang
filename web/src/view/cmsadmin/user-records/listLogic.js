// CMS admin member browse/favourite/play-record list logic (pure, no requests,
// no Vue, no DOM).
//
// Frontend mirror of `GET /admin/user-records` + `DELETE /admin/user-records`
// (v11 `app/admin/controller/UserRecord.php::index/destroy` + `AdminUserRecordsListValidate`
// + `UserRecordIdsValidate`, stage 18S). The list endpoint accepts only the
// seven whitelisted query keys `mid`/`type`/`user_id`/`from`/`to`/`page`/
// `per_page` (any other key is 422 `validation_failed`); the delete endpoint
// accepts exactly `{ids: int[]}` (1..1000 strict positive integers, no
// `{all:true}`). `from`/`to` must both be present or both absent and the range
// must not exceed 90 days (the cross-field rule lives in the Go service).
//
// The management endpoint runs behind the GVA interceptor, whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error). Everything here is
// injectable and pure data so the list can be driven and tested with node:test
// without the network, a real store or Element Plus. No record data is
// fabricated anywhere in this module.

// ---- Wire contract constants -------------------------------------------------

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 UserRecordIdsValidate + BatchDeleteTarget::MAX_IDS: ids must be a
// 1..1000-item list of strict positive integers.
export const MAX_IDS = 1000

// v11 UserRecordService::ADMIN_LIST_MAX_RANGE_DAYS: from/to span cap.
export const MAX_RANGE_DAYS = 90

// user_record.mid → content module label (v11 MID_VOD..MID_MANGA).
export const MID_LABELS = Object.freeze({
  1: '视频',
  2: '文章',
  3: '专题',
  8: '演员',
  9: '角色',
  11: '网站',
  12: '漫画'
})

export const MID_OPTIONS = Object.freeze(
  Object.entries(MID_LABELS).map(([value, label]) => ({ value: Number(value), label }))
)

// user_record.type → behaviour label (v11 UserRecordService TYPE_*).
export const TYPE_LABELS = Object.freeze({
  1: '浏览',
  2: '收藏',
  3: '想看',
  4: '播放',
  5: '下载'
})

export const TYPE_OPTIONS = Object.freeze(
  Object.entries(TYPE_LABELS).map(([value, label]) => ({ value: Number(value), label }))
)

// The exact GVA Casbin denial message kept in the envelope's Msg field when a
// code===7 response on HTTP 200 carries no machine code (missing
// user_record.read), mirroring server/api/v1/cmsadmin/user-records/*.go.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers -------------------------------------------------------

const asString = (v) => {
  if (typeof v === 'string') return v
  if (v === null || v === undefined) return ''
  return String(v)
}

const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

// runeCount counts Unicode code points (matching Go utf8.RuneCountInString).
export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// toNonNegativeInt maps v to a non-negative integer (v11 strict_uint), or null
// (no filter), or undefined (invalid). 0 is a valid filter value (distinct
// from null), matching strict_uint's "non-negative" rule.
function toNonNegativeInt(v) {
  if (v === null || v === undefined || v === '') return null
  if (Number.isInteger(v)) return v >= 0 ? v : undefined
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return Number.isSafeInteger(n) && n >= 0 ? n : undefined
  }
  return undefined
}

// toPositiveInt maps v to a positive integer, or null when it is not one.
function toPositiveInt(v) {
  if (Number.isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// toDateValue parses a strict YYYY-MM-DD string into a Date (UTC midnight), or
// returns null when it is not a real calendar date.
function toDateValue(s) {
  if (typeof s !== 'string') return null
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s.trim())
  if (!m) return null
  const y = Number(m[1])
  const mo = Number(m[2])
  const d = Number(m[3])
  const dt = new Date(Date.UTC(y, mo - 1, d))
  if (
    dt.getUTCFullYear() !== y ||
    dt.getUTCMonth() !== mo - 1 ||
    dt.getUTCDate() !== d
  ) {
    return null
  }
  return dt
}

// ---- Query building -----------------------------------------------------------

// buildQuery validates page/per_page/mid/type/user_id and the from/to pair
// against the v11 contract and returns the wire shape. It only emits the seven
// whitelisted keys; a stray key can never be sent. mid/type/user_id are omitted
// when unset, so "no filter" stays distinct from a filter value (including 0).
// from/to must both be present or both absent, end must not precede start, and
// the span must not exceed MAX_RANGE_DAYS (mirroring the Go service rule).
//
// Returns { ok: true, query: {page, per_page, ...}, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({
  page = DEFAULT_PAGE,
  perPage = DEFAULT_PER_PAGE,
  mid = null,
  type = null,
  userId = null,
  from = '',
  to = ''
} = {}) {
  const errors = []

  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  }

  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  }

  const query = { page: p, per_page: pp }

  const m = toNonNegativeInt(mid)
  if (m === undefined) {
    errors.push({ field: 'mid', message: 'mid 必须是非负整数' })
  } else if (m !== null) {
    query.mid = m
  }

  const t = toNonNegativeInt(type)
  if (t === undefined) {
    errors.push({ field: 'type', message: 'type 必须是非负整数' })
  } else if (t !== null) {
    query.type = t
  }

  const uid = toNonNegativeInt(userId)
  if (uid === undefined) {
    errors.push({ field: 'user_id', message: 'user_id 必须是非负整数' })
  } else if (uid !== null) {
    query.user_id = uid
  }

  const fromStr = typeof from === 'string' ? from.trim() : ''
  const toStr = typeof to === 'string' ? to.trim() : ''
  const hasFrom = fromStr !== ''
  const hasTo = toStr !== ''
  if (hasFrom !== hasTo) {
    errors.push({ field: 'date_range', message: 'from 与 to 必须同时提供或同时缺省' })
  } else if (hasFrom) {
    const fromVal = toDateValue(fromStr)
    const toVal = toDateValue(toStr)
    if (fromVal === null || toVal === null) {
      errors.push({ field: 'date_range', message: 'from/to 必须是合法的 YYYY-MM-DD 日期' })
    } else if (toVal.getTime() < fromVal.getTime()) {
      errors.push({ field: 'date_range', message: 'to 不能早于 from' })
    } else if ((toVal.getTime() - fromVal.getTime()) / 86400000 > MAX_RANGE_DAYS) {
      errors.push({ field: 'date_range', message: `from/to 区间不能超过 ${MAX_RANGE_DAYS} 天` })
    } else {
      query.from = fromStr
      query.to = toStr
    }
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// validateDeleteIds validates the selected row ids against the delete contract
// (1..MAX_IDS strict positive integers). Returns { ok, ids, errors }.
export function validateDeleteIds(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: '请选择要删除的记录' }] }
  }
  if (ids.length > MAX_IDS) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: `ids 不能超过 ${MAX_IDS} 条` }] }
  }
  const clean = []
  const errors = []
  for (const v of ids) {
    const n = Number(v)
    if (!Number.isSafeInteger(n) || n <= 0) {
      errors.push({ field: 'ids', message: 'ids 必须是正整数' })
      break
    }
    clean.push(n)
  }
  if (errors.length) return { ok: false, ids: [], errors }
  return { ok: true, ids: clean, errors: [] }
}

// ---- Row normalization ---------------------------------------------------------

// midLabel / typeLabel map stored ids to Chinese labels; unknown/empty values
// are shown as '-' (never mislabelled).
export function midLabel(mid) {
  if (mid === null || mid === undefined || mid === '') return '-'
  const n = Number(mid)
  if (!Number.isInteger(n)) return '-'
  return MID_LABELS[n] !== undefined ? MID_LABELS[n] : asString(mid)
}

export function typeLabel(type) {
  if (type === null || type === undefined || type === '') return '-'
  const n = Number(type)
  if (!Number.isInteger(n)) return '-'
  return TYPE_LABELS[n] !== undefined ? TYPE_LABELS[n] : asString(type)
}

// normalizeRow maps one server record row ({id, user_id, user_name, mid, type,
// rid, title, sid, nid, points, position, duration, touch, created_at}) to
// typed view fields with safe defaults. Returns null for a non-object row.
export function normalizeRow(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    userId: asInt(row.user_id),
    userName: asString(row.user_name),
    mid: asInt(row.mid),
    midLabel: midLabel(row.mid),
    type: asInt(row.type),
    typeLabel: typeLabel(row.type),
    rid: asInt(row.rid),
    title: asString(row.title),
    sid: asInt(row.sid),
    nid: asInt(row.nid),
    points: asInt(row.points),
    position: asInt(row.position),
    duration: asInt(row.duration),
    touch: asInt(row.touch),
    createdAt:
      row.created_at === null || row.created_at === undefined
        ? ''
        : asString(row.created_at)
  }
}

// ---- Response envelope (GVA management envelope) -------------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`.
function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  return `http_${status}`
}

// parseListData parses the GVA list `data` payload — {items, pagination} —
// strictly.
export function parseListData(data) {
  if (!data || typeof data !== 'object') {
    return makeError('invalid_response', '响应格式不正确', 200)
  }
  if (!Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确（缺少 items）', 200)
  }
  const p = data.pagination
  if (!p || typeof p !== 'object') {
    return makeError('invalid_response', '响应格式不正确（缺少 pagination）', 200)
  }
  const items = data.items.map(normalizeRow).filter((row) => row !== null)
  return {
    ok: true,
    items,
    pagination: {
      page: Number(p.page ?? DEFAULT_PAGE),
      per_page: Number(p.per_page ?? DEFAULT_PER_PAGE),
      total: Number(p.total ?? 0),
      total_pages: Number(p.total_pages ?? 0)
    }
  }
}

// parseGvaListResponse parses whatever the shared request layer resolves to for
// a 2xx response.
export function parseGvaListResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return parseListData(envelope)
  }
  if (envelope.code === 0) {
    return parseListData(envelope.data)
  }
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

// parseHttpError maps an axios-style rejection to the same normalized shape.
export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message =
      typeof data.msg === 'string' && data.msg
        ? data.msg
        : resp.statusText || '请求失败'
    return makeError(machine || statusCode(status), message, status)
  }
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// parseGvaMutationResponse parses a non-list GVA envelope ({deleted:n}) for the
// delete path: {ok:true, data} or {ok:false, code, message, httpStatus}.
export function parseGvaMutationResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code === 0) {
    return { ok: true, data: envelope.data }
  }
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

// ---- List state machine (injectable fetch, testable without Vue) --------------

// createListModel drives the loading / empty / error / forbidden states of the
// page. `fetchPage` receives the built query object and must resolve to the
// normalized result of parseGvaListResponse/parseHttpError. `state` may be
// supplied by the caller (e.g. a Vue `reactive` object).
export function createListModel({ fetchPage, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | success | empty | error | forbidden
      items: [],
      pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
      error: null, // { code, message }
      query: {
        page: DEFAULT_PAGE,
        perPage: DEFAULT_PER_PAGE,
        mid: null,
        type: null,
        userId: null,
        from: '',
        to: ''
      }
    }

  const setQuery = (next) => {
    state.query = { ...state.query, ...next }
  }

  async function load() {
    const built = buildQuery(state.query)
    if (!built.ok) {
      state.phase = 'error'
      state.error = { code: 'validation_failed', message: built.errors[0].message }
      state.items = []
      return state
    }
    state.phase = 'loading'
    state.error = null
    let result
    try {
      result = await fetchPage(built.query)
    } catch (err) {
      result = parseHttpError(err)
    }
    if (!result.ok) {
      state.items = []
      state.error = { code: result.code, message: result.message }
      state.phase =
        result.code === 'forbidden' || result.httpStatus === 403
          ? 'forbidden'
          : 'error'
      return state
    }
    state.items = result.items
    state.pagination = result.pagination
    state.error = null
    state.phase = result.items.length === 0 ? 'empty' : 'success'
    return state
  }

  return { state, setQuery, load }
}

// formatErrorTitle composes the alert title shown in the error state.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
