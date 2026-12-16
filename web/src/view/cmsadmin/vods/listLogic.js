// CMS admin vods list page logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/vods` (v11 `app/admin/controller/Vod.php::index`
// + `VodListValidate` + `VodListFilter::fromArray`). Two halves:
//
//   1. Request query building — mirrors VodListValidate (page/per_page/order/
//      repeat) and the 22 filter fields of VodListFilter::fromArray, so the page
//      can never send a key/value the server would 422 on.
//   2. Response envelope parsing — the management endpoint runs behind the GVA
//      interceptor (`server/model/common/response` + `web/src/utils/request.js`),
//      whose envelope is `{code, data, msg}` (code===0 success, code===7 error).
//      The v11 shared envelope `{status,error,message,trace_id}` is the *frontend*
//      /public-API shape and must NOT be mixed in here (docs/reference/raw/gva.md:
//      "在管理端 adapter 映射，不混成一个信封"). Everything is injectable and
//      pure data so the list can be driven and tested without the network, a
//      real store or Element Plus.

// ---- Query-shape constants (VodListValidate) --------------------------------

export const ORDER_OPTIONS = Object.freeze([
  'updated_at',
  'id',
  'hits',
  'hits_day',
  'hits_week',
  'hits_month',
  'level'
])

export const DEFAULT_ORDER = 'updated_at'
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// `level` 的两个区间取值（issue #776），与 0..9 数字并列。
export const LEVEL_SCOPES = Object.freeze(['recommended', 'not_recommended'])
export const PIC_OPTIONS = Object.freeze([
  'empty',
  'non_empty',
  'external',
  'sync_failed'
])

export const STATUS_OPTIONS = Object.freeze([
  { value: 0, label: '待审' },
  { value: 1, label: '已审' },
  { value: 2, label: '驳回' },
  { value: 3, label: '草稿' },
  { value: 4, label: '定时' }
])

// ---- Filter field descriptors (VodListFilter::ALLOWED_KEYS) ------------------

const UINT = 'uint'
const FLAG = 'flag'
const STRING = 'string'
const CODE = 'code'
const ENUM = 'enum'
const LEVEL = 'level'
const BOOL = 'bool'

// Full filter field set, in the same shape as the server value object. `kind`
// drives validation in validateFilterValue; `min`/`max`/`maxLen`/`options`
// carry the per-field constraints. Values absent from a draft are treated as
// "not submitted" and omitted from the query (the server treats them as null).
export const vodFilterFields = Object.freeze([
  { key: 'type_id', label: '分类ID', kind: UINT, min: 1, max: 4294967295 },
  { key: 'level', label: '推荐位', kind: LEVEL, min: 0, max: 9 },
  { key: 'status', label: '状态', kind: UINT, min: 0, max: 4, options: STATUS_OPTIONS },
  { key: 'is_locked', label: '锁定', kind: FLAG },
  { key: 'copyright', label: '版权', kind: FLAG },
  { key: 'is_end', label: '完结', kind: FLAG },
  { key: 'has_plot', label: '有分集剧情', kind: FLAG },
  { key: 'has_play', label: '有播放地址', kind: FLAG },
  { key: 'has_points', label: '积分片', kind: FLAG },
  { key: 'role', label: '有角色', kind: FLAG },
  // v10 只实现了 url==1；枚举收紧到唯一合法值 1（无 url 地址）。
  { key: 'url', label: '无播放地址', kind: UINT, min: 1, max: 1 },
  { key: 'state', label: '地区', kind: STRING, maxLen: 30 },
  { key: 'area', label: '区域', kind: STRING, maxLen: 20 },
  { key: 'lang', label: '语言', kind: STRING, maxLen: 20 },
  { key: 'weekday', label: '更新周期', kind: STRING, maxLen: 30 },
  { key: 'player', label: '播放器', kind: CODE },
  { key: 'downer', label: '下载器', kind: CODE },
  { key: 'server', label: '线路服务器', kind: CODE },
  { key: 'pic', label: '图片状态', kind: ENUM, options: PIC_OPTIONS },
  { key: 'wd', label: '关键词', kind: STRING, maxLen: 100 },
  { key: 'recycle', label: '回收站', kind: BOOL },
  { key: 'check', label: '检查状态', kind: UINT, min: 0, max: 4 }
])

const fieldByKey = new Map(vodFilterFields.map((f) => [f.key, f]))

// ---- Primitive parsers (mirror VodListFilter static factories) ---------------

// strict uint: PHP-native int >= 0, or a digit-only string without leading zeros
// (except "0" itself). Returns the number, or null when the value is "not set".
function parseStrictUint(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw === 'number') {
    return Number.isInteger(raw) && raw >= 0 ? raw : undefined
  }
  if (typeof raw !== 'string') return undefined
  if (!/^\d+$/.test(raw)) return undefined
  if (raw !== '0' && raw[0] === '0') return undefined
  return Number(raw)
}

function parseUint(raw, min, max) {
  const n = parseStrictUint(raw)
  if (n === null) return null
  if (n === undefined || n < min || n > max) return undefined
  return n
}

function parseFlag(raw) {
  return parseUint(raw, 0, 1)
}

// FormatCharGuard subset: the server rejects the full Unicode `\p{Cf}` class
// (except ZWNJ U+200C / ZWJ U+200D / SHY U+00AD) plus ASCII controls, DEL and
// U+2028/U+2029. The client mirrors the clearly-unsafe subset — ASCII controls
// (checked via charCodeAt so the regex carries no control-character escapes),
// DEL, the two line/paragraph separators and the common bidi-override /
// zero-width / BOM code points — without shipping a whole Unicode Cf table.
// It is strictly a client-side pre-check; the server remains authoritative.
const DISALLOWED_FORMAT_RE =
  /[\u2028\u2029\u200B\u200E\u200F\u202A-\u202E\u2060\u2066-\u2069\u061C\uFEFF]/

function hasDisallowedChar(value) {
  if (DISALLOWED_FORMAT_RE.test(value)) return true
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

function parseString(raw, maxLen) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  // mb_strlen semantics: count Unicode code points, not UTF-16 code units.
  if (v.length === 0 || Array.from(v).length > maxLen) return undefined
  if (hasDisallowedChar(v)) return undefined
  return v
}

function parseCode(raw) {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'string') return undefined
  let code = raw.trim()
  if (code === '') return undefined
  // 纯数字自动追加 `_`，之后必须匹配 ^[A-Za-z0-9_-]{1,30}$（none 也满足）。
  if (/^\d+$/.test(code)) code += '_'
  if (!/^[A-Za-z0-9_-]{1,30}$/.test(code)) return undefined
  return code
}

function parseEnum(raw, options) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw !== 'string' || !options.includes(raw)) return undefined
  return raw
}

function parseLevel(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw === 'string' && LEVEL_SCOPES.includes(raw)) return raw
  return parseUint(raw, 0, 9)
}

// boolFlag (`recycle`) and `repeat` only accept 1/'1'/0/'0' on the wire. We
// normalize every boolean value to the string form '1'/'0' so axios serializes
// it as `recycle=1` / `recycle=0` instead of `recycle=true` / `recycle=false`
// (which the server rejects with 422 `validation_failed`).
function parseBool(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (raw === true || raw === 1 || raw === '1') return '1'
  if (raw === false || raw === 0 || raw === '0') return '0'
  return undefined
}

// validateFilterValue validates a single draft value against its field
// descriptor. Returns { ok: true, value } (value=null means "not submitted") or
// { ok: false, message }.
export function validateFilterValue(field, raw) {
  let value
  switch (field.kind) {
    case UINT:
      value = parseUint(raw, field.min, field.max)
      break
    case FLAG:
      value = parseFlag(raw)
      break
    case STRING:
      value = parseString(raw, field.maxLen)
      break
    case CODE:
      value = parseCode(raw)
      break
    case ENUM:
      value = parseEnum(raw, field.options)
      break
    case LEVEL:
      value = parseLevel(raw)
      break
    case BOOL:
      value = parseBool(raw)
      break
    default:
      return { ok: false, message: `${field.label} 类型未知: ${field.kind}` }
  }
  if (value === undefined) return { ok: false, message: `${field.label} 取值不合法` }
  return { ok: true, value }
}

// normalizeFilters takes the page's typed filter draft (numbers / strings /
// booleans keyed by field name) and returns the validated, server-shaped filter
// object (null / normalized values only). Unknown keys are rejected so the page
// can never send a key the server would 422 on.
export function normalizeFilters(draft) {
  const out = {}
  const errors = []
  for (const key of Object.keys(draft || {})) {
    const field = fieldByKey.get(key)
    if (!field) {
      errors.push({ field: key, message: `未知筛选字段: ${key}` })
      continue
    }
    const res = validateFilterValue(field, draft[key])
    if (!res.ok) {
      errors.push({ field: key, message: res.message })
    } else if (res.value !== null) {
      out[key] = res.value
    }
  }
  return { filters: out, errors }
}

// ---- Query validation (VodListValidate + VodListFilter) ----------------------

// validateQuery mirrors the server-side validation of the raw GET query string:
// `page`/`per_page`/`order`/`repeat` from VodListValidate, plus every filter
// field from VodListFilter. `query` values are the raw URL-string form.
export function validateQuery(query = {}) {
  const errors = []

  const page = parseUint(query.page ?? DEFAULT_PAGE, 1, Number.MAX_SAFE_INTEGER)
  if (page === undefined) errors.push({ field: 'page', message: 'page 必须是大于等于 1 的整数' })

  const perPage = parseUint(query.per_page ?? DEFAULT_PER_PAGE, 1, MAX_PER_PAGE)
  if (perPage === undefined) {
    errors.push({ field: 'per_page', message: `per_page 必须在 1 到 ${MAX_PER_PAGE} 之间` })
  }

  const order = query.order ?? DEFAULT_ORDER
  if (typeof order !== 'string' || !ORDER_OPTIONS.includes(order)) {
    errors.push({ field: 'order', message: 'order 取值不合法' })
  }

  const repeatRaw = query.repeat ?? '0'
  const repeat = parseBool(repeatRaw)
  if (repeat === undefined) errors.push({ field: 'repeat', message: 'repeat 只能是 0 或 1' })

  const filterErrors = []
  for (const key of Object.keys(query)) {
    if (['page', 'per_page', 'order', 'repeat'].includes(key)) continue
    const field = fieldByKey.get(key)
    if (!field) {
      errors.push({ field: key, message: `未知筛选字段: ${key}` })
      continue
    }
    const res = validateFilterValue(field, query[key])
    if (!res.ok) filterErrors.push({ field: key, message: res.message })
  }

  if (filterErrors.length) errors.push(...filterErrors)

  return { ok: errors.length === 0, errors }
}

// ---- Request query building --------------------------------------------------

// buildQuery validates the current page state and produces the GET query params
// for /admin/vods. Only submitted filter fields are included; page/per_page/
// order/repeat are always present. Boolean filters are emitted in their wire
// form ('1'/'0'), never as JS booleans, and `repeat` is normalized through
// parseBool so a string '0' is never mistaken for truthy.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, order = DEFAULT_ORDER, repeat = false, filters = {} } = {}) {
  const { filters: normalized, errors } = normalizeFilters(filters)
  if (errors.length) return { ok: false, query: null, errors }

  const repeatWire = parseBool(repeat)
  if (repeatWire !== '1' && repeatWire !== '0') {
    return { ok: false, query: null, errors: [{ field: 'repeat', message: 'repeat 只能是 0 或 1' }] }
  }

  const shape = {
    page,
    per_page: perPage,
    order,
    repeat: repeatWire
  }
  const check = validateQuery(shape)
  if (!check.ok) return { ok: false, query: null, errors: check.errors }

  return { ok: true, query: { ...shape, ...normalized }, errors: [] }
}

// ---- Response envelope (GVA management envelope) -----------------------------

// The shared request layer (web/src/utils/request.js) resolves a successful GVA
// response to `response.data` — i.e. `{code:0, data, msg}` — and rejects (axios
// rejection) on non-2xx statuses with `error.response.data` = `{code:7, data, msg}`.
// The normalized result is always one of:
//   { ok: true,  items: [], pagination: {page, per_page, total, total_pages} }
//   { ok: false, code: '<machine-code>', message: '<human text>', httpStatus }
//
// `trace_id` does not exist on the management envelope and is therefore absent.

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`
// (e.g. `{code:7, data:{error:"forbidden"}, msg}`). `data` may be null (JWT
// 401) or an empty object (Casbin denial), in which case there is no code.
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

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go) and the
// coarse-point denial text (server/api/v1/cmsadmin/*.go writeError). A code===7
// response on HTTP 200 with this message and no machine code is a permission
// denial, not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// parseListData parses the GVA `data` payload — `{items, pagination}` — strictly.
// Missing/non-array `items` or missing `pagination` are `invalid_response`, never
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
  return {
    ok: true,
    items: data.items,
    pagination: {
      page: Number(p.page ?? DEFAULT_PAGE),
      per_page: Number(p.per_page ?? DEFAULT_PER_PAGE),
      total: Number(p.total ?? 0),
      total_pages: Number(p.total_pages ?? 0)
    }
  }
}

// parseGvaListResponse parses whatever the shared request layer resolves to for
// a 2xx response:
//   - `{code:0, data:{items,pagination}, msg}` → success list
//   - `{code:7, data:{error}, msg}`             → business error (HTTP 200)
//   - a raw axios `response` (body had no numeric `code`) → parsed defensively
export function parseGvaListResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    // No GVA envelope (e.g. a bare payload or a non-GVA body). Try the payload
    // directly; parseListData rejects anything that is not {items,pagination}.
    return parseListData(envelope)
  }
  if (envelope.code === 0) {
    return parseListData(envelope.data)
  }
  // code !== 0 on a 2xx response: business/middleware failure. The Casbin
  // denial arrives as HTTP 200 + code 7 + msg "权限不足" with no machine code.
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

// parseHttpError maps an axios-style rejection to the same normalized shape.
// The GVA error body is `{code:7, data:{error}|null, msg}`; 401/403/422 carry
// the machine code in `data.error` when the handler set it, otherwise the code
// is derived from the HTTP status. Network failures (no response) map to
// `network`.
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
  // Non-GVA error body (plain text / reverse proxy): fall back to status code.
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// ---- List state machine (injectable fetch, testable without Vue) -------------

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
        order: DEFAULT_ORDER,
        repeat: false,
        filters: {}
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

// ---- Display helpers ---------------------------------------------------------

export function statusLabel(status) {
  const found = STATUS_OPTIONS.find((s) => s.value === Number(status))
  return found ? found.label : String(status)
}

export function picLabel(pic) {
  const map = {
    empty: '无图',
    non_empty: '有图',
    external: '外链',
    sync_failed: '同步失败'
  }
  return map[pic] || pic
}

// formatErrorTitle composes the alert title shown in the error state. The GVA
// management envelope carries the human-readable text in `msg`, mapped onto
// `error.message` by the parsers; there is no trace_id on this envelope.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
