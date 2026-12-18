// CMS admin comments list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/comments` (v11 `app/admin/controller/Comment.php::index`
// + `CommentAdminListValidate` + `CommentService::adminList`, trace V30043).
// The page only owns the read-only paginated list; the audit/block/delete
// endpoints (POST /admin/comments/audit, POST /admin/comments/block,
// DELETE /admin/comments) are separate contracts and stay out of scope here —
// their menu/router wiring is the integrator's job, exactly like the sibling
// cmsadmin/* slices.
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error). The `data` payload of
// the list mirrors v11 ApiResponse::paginated:
// `{items: [...], pagination: {page, per_page, total, total_pages}}`.
//
// Everything is injectable and pure data so the list can be driven and tested
// with node:test without the network, a real store or Element Plus. No comment
// data is fabricated anywhere in this module.

// ---- Contract constants ------------------------------------------------------

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 CommentAdminListValidate keyword bound: `keyword` is max 100 characters,
// counted in Unicode code points (matching mb_strlen), not UTF-16 code units.
export const KEYWORD_MAX_LEN = 100

// v11 CommentService::MID_LIST (assertKnownMid). The admin list rejects any mid
// outside this set with 422 (trace V30043 422 branch).
export const MID_VALUES = Object.freeze([1, 2, 3, 8, 9, 11, 12])

// v11 CommentService::MID_TARGET_TABLE — the target label for each mid shown in
// the admin list's "所属内容" column.
export const MID_LABELS = Object.freeze({
  1: '影片',
  2: '文章',
  3: '专题',
  8: '演员',
  9: '角色',
  11: '网站',
  12: '漫画'
})

export const MID_FILTER_OPTIONS = Object.freeze(
  MID_VALUES.map((value) => ({ value, label: MID_LABELS[value] }))
)

// comment.status is two states sharing one column (11-social.md B/C):
// 0 = 待审/屏蔽, 1 = 通过.
export const STATUS_PENDING = 0
export const STATUS_APPROVED = 1

export const STATUS_OPTIONS = Object.freeze([
  { value: STATUS_PENDING, label: '待审/屏蔽' },
  { value: STATUS_APPROVED, label: '通过' }
])

// comment.report filter is a boolean-style filter (CommentAdminListValidate):
// 0 = only report=0, 1 = only report>0. It is never a per-count filter.
export const REPORT_FILTER_OPTIONS = Object.freeze([
  { value: 0, label: '未被举报' },
  { value: 1, label: '被举报' }
])

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go) and the
// coarse-point denial text (server/api/v1/cmsadmin/*.go writeError). A code===7
// response on HTTP 200 with this message and no machine code is a permission
// denial, not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers --------------------------------------------------------

const asString = (v) => {
  if (typeof v === 'string') return v
  if (v === null || v === undefined) return ''
  return String(v)
}

const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

// runeCount counts Unicode code points (matching mb_strlen), so a keyword full
// of CJK-extension-B / emoji characters is counted by code point, not by UTF-16
// surrogate pairs.
export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// parseDigits parses an optional non-negative integer filter value from its wire
// or form shape. Returns null (not set — ''/null/undefined), undefined (invalid),
// or the non-negative integer. Leading zeros are rejected except for "0" itself,
// mirroring the server's strict integer rule.
function parseDigits(v) {
  if (v === null || v === undefined || v === '') return null
  if (typeof v === 'number') {
    return Number.isInteger(v) && v >= 0 && Number.isSafeInteger(v) ? v : undefined
  }
  if (typeof v === 'string') {
    if (!/^\d+$/.test(v)) return undefined
    if (v !== '0' && v[0] === '0') return undefined
    const n = Number(v)
    return Number.isSafeInteger(n) ? n : undefined
  }
  return undefined
}

// toMid maps the mid filter input to a whitelisted value, null (no filter), or
// undefined (invalid). Unlike search logs, comments reject mid=0 (MID_LIST has
// no 0).
function toMid(v) {
  if (v === null || v === undefined || v === '') return null
  if (typeof v === 'number' && Number.isInteger(v)) return MID_VALUES.includes(v) ? v : undefined
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return MID_VALUES.includes(n) ? n : undefined
  }
  return undefined
}

// toZeroOne maps a status/report filter to 0/1, null (no filter), or undefined
// (invalid).
function toZeroOne(v) {
  if (v === null || v === undefined || v === '') return null
  if (typeof v === 'number') return v === 0 || v === 1 ? v : undefined
  if (typeof v === 'string') return v === '0' || v === '1' ? Number(v) : undefined
  return undefined
}

// ---- Query building ------------------------------------------------------------

// buildQuery validates page/per_page/keyword/mid/rid/status/report/user_id
// against the CommentAdminListValidate contract and returns the wire shape. Only
// the eight whitelisted keys are ever emitted; the server 422s any unknown key,
// but this page never invents one. keyword is trimmed and omitted when empty;
// numeric filters are omitted when unset (null/''), so "no filter" stays distinct
// from an explicit invalid value (which is a validation error, matching 422).
//
// Returns { ok: true, query: {...}, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({
  page = DEFAULT_PAGE,
  perPage = DEFAULT_PER_PAGE,
  keyword = '',
  mid = null,
  rid = null,
  status = null,
  report = null,
  userId = null
} = {}) {
  const errors = []

  const p = parseDigits(page)
  if (p === null || p === undefined || p < 1) {
    errors.push({ field: 'page', message: 'page 必须是大于等于 1 的整数' })
  }

  const pp = parseDigits(perPage)
  if (pp === null || pp === undefined || pp < 1 || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须在 1 到 ${MAX_PER_PAGE} 之间` })
  }

  const query = { page: p, per_page: pp }

  const kw = typeof keyword === 'string' ? keyword.trim() : ''
  if (kw !== '') {
    if (runeCount(kw) > KEYWORD_MAX_LEN) {
      errors.push({ field: 'keyword', message: `keyword 最多 ${KEYWORD_MAX_LEN} 字` })
    } else {
      query.keyword = kw
    }
  }

  const m = toMid(mid)
  if (m === undefined) {
    errors.push({ field: 'mid', message: 'mid 取值不合法' })
  } else if (m !== null) {
    query.mid = m
  }

  const r = parseDigits(rid)
  if (r === undefined) {
    errors.push({ field: 'rid', message: 'rid 必须是大于 0 的整数' })
  } else if (r !== null) {
    if (r < 1) errors.push({ field: 'rid', message: 'rid 必须大于 0' })
    else query.rid = r
  }

  const s = toZeroOne(status)
  if (s === undefined) {
    errors.push({ field: 'status', message: 'status 只能是 0 或 1' })
  } else if (s !== null) {
    query.status = s
  }

  const rp = toZeroOne(report)
  if (rp === undefined) {
    errors.push({ field: 'report', message: 'report 只能是 0 或 1' })
  } else if (rp !== null) {
    query.report = rp
  }

  const uid = parseDigits(userId)
  if (uid === undefined) {
    errors.push({ field: 'user_id', message: 'user_id 必须是大于等于 0 的整数' })
  } else if (uid !== null) {
    query.user_id = uid
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// ---- Row normalization ---------------------------------------------------------

// normalizeTarget maps the server's `target` field ({name, url} | null). A
// content that no longer exists arrives as null (v11 "数据已删除"); a missing
// url (link build failure) arrives as an empty string and is kept as ''.
export function normalizeTarget(target) {
  if (!target || typeof target !== 'object') return null
  return {
    name: asString(target.name),
    url: asString(target.url)
  }
}

// normalizeRow maps one server comment row ({id, mid, rid, pid, user_id,
// user_name, name, ip, content, status, up, down, reply_count, report,
// created_at, target}) to typed fields with safe defaults, so a missing/null
// field can never crash the table renderer, and unknown columns are never
// surfaced. Returns null for a non-object row.
export function normalizeRow(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    mid: asInt(row.mid),
    midLabel: midLabel(row.mid),
    rid: asInt(row.rid),
    pid: asInt(row.pid),
    userId: asInt(row.user_id),
    userName: asString(row.user_name),
    name: asString(row.name),
    ip: asString(row.ip),
    content: asString(row.content),
    status: asInt(row.status),
    statusLabel: statusLabel(row.status),
    up: asInt(row.up),
    down: asInt(row.down),
    replyCount: asInt(row.reply_count),
    report: asInt(row.report),
    createdAt: row.created_at === null || row.created_at === undefined
      ? ''
      : asString(row.created_at),
    target: normalizeTarget(row.target)
  }
}

// midLabel maps a comment mid to display text; unknown values are shown as the
// raw number so a new domain id is never mislabelled.
export function midLabel(mid) {
  const n = Number(mid)
  if (!Number.isFinite(n)) return '-'
  const label = MID_LABELS[n]
  return label !== undefined ? label : String(n)
}

// statusLabel maps comment.status to display text. 0 = 待审/屏蔽, 1 = 通过;
// anything else is shown as-is (never silently relabelled).
export function statusLabel(status) {
  const s = Number(status)
  if (s === STATUS_APPROVED) return '通过'
  if (s === STATUS_PENDING) return '待审/屏蔽'
  return String(status)
}

// displayName renders the author column: the login account (user_name) when the
// author is a registered member, else the comment's name snapshot (e.g. 游客).
export function displayName(row) {
  if (!row || typeof row !== 'object') return ''
  return row.userName !== '' ? row.userName : row.name
}

// ---- Response envelope (GVA management envelope) -------------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`
// (e.g. `{code:7, data:{error:"forbidden"}, msg}`). `data` may be null (JWT 401)
// or an empty object (Casbin denial), in which case there is no code.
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

// parseListData parses the GVA list `data` payload — {items, pagination} — strictly.
// Missing/non-array items or missing pagination are invalid_response, never
// silently degraded to an empty success list.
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

// parseGvaListResponse parses whatever the shared request layer resolves to for a
// 2xx response:
//   - {code:0, data:{items,pagination}, msg} → success list
//   - {code:7, data:{error}, msg}             → business error (HTTP 200)
//   - a raw axios `response` (body had no numeric `code`) → parsed defensively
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
// The GVA error body is {code:7, data:{error}|null, msg}; 401/403/422 carry the
// machine code in data.error when the handler set it, otherwise the code is
// derived from the HTTP status. Network failures (no response) map to `network`.
export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message = typeof data.msg === 'string' && data.msg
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

// ---- List state machine (injectable fetch, testable without Vue) --------------

// createListModel drives the loading / empty / error / forbidden states of the
// page. `fetchPage` is injected: it receives the built query object and must
// resolve to the normalized result of parseGvaListResponse/parseHttpError.
// `state` may be supplied by the caller (e.g. a Vue `reactive` object) so the
// model mutates the same object the template observes; otherwise a plain object
// is created (used by the tests).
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
        keyword: '',
        mid: null,
        rid: '',
        status: null,
        report: null,
        userId: ''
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
      // Only an actual permission denial gets the dedicated forbidden state.
      // 401 already redirects to login inside the shared request layer, so it
      // falls back to the generic error state here (defensive only).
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

// ---- Display helpers -----------------------------------------------------------

// formatErrorTitle composes the alert title shown in the error state. The GVA
// management envelope carries the human-readable text in `msg`, mapped onto
// `error.message` by the parsers; there is no trace_id on this envelope.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
