// CMS admin notifications list page logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/notifications` (v11
// `app/admin/controller/Notification.php::index` + `NotifyAdminListValidate` +
// `NotifyService::adminList`). Two halves:
//
//   1. Request query building — mirrors NotifyAdminListValidate
//      (user_id/type/is_read/keyword/page/per_page) and the controller's
//      `array_diff_key` whitelist, so the page can never send a key/value the
//      server would 422 on.
//   2. Response envelope parsing — the management endpoint runs behind the GVA
//      interceptor (`server/model/common/response` + `web/src/utils/request.js`),
//      whose envelope is `{code, data, msg}` (code===0 success, code===7 error).
//      `data` is the v11 paginated shape `{items, pagination:{page, per_page,
//      total, total_pages}}` (ApiResponse::paginated); each item is the
//      NotifyService::formatAdmin DTO `{id, user_id, type, title, content, link,
//      is_read, is_broadcast, created_at}`. Everything is injectable and pure so
//      the list can be driven and tested without the network, a real store or
//      Element Plus. No notification data is fabricated anywhere in this module.

// ---- Query-shape constants (NotifyAdminListValidate) ------------------------

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 Pagination::PAGE_MAX (offset overflow guard), mirrored by the Go adapter
// server/api/v1/cmsadmin/notify/notify.go `pageMax`.
export const PAGE_MAX = 1000000000

// `is_read` only accepts 0/1 on the wire (NotifyAdminListValidate `in:0,1`).
export const IS_READ_OPTIONS = Object.freeze([
  { value: 0, label: '未读' },
  { value: 1, label: '已读' }
])

// ---- Filter field descriptors (controller array_diff_key whitelist) ---------

const UINT = 'uint'
const FLAG = 'flag'
const STRING = 'string'

// The only keys the controller accepts for `GET /admin/notifications`. `user_id`
// is integer >= 0 (0 selects the single broadcast row); `type` is a short-name
// string (<= 20 chars, resolved against the type registry server-side); `is_read`
// is 0/1; `keyword` is a title fuzzy match (<= 100 chars). Any other key is a
// 422 `validation_failed` on the server, so the page never emits one.
export const notificationFilterFields = Object.freeze([
  { key: 'user_id', label: '会员ID', kind: UINT, min: 0, max: Number.MAX_SAFE_INTEGER },
  { key: 'type', label: '类型', kind: STRING, maxLen: 20 },
  { key: 'is_read', label: '已读状态', kind: FLAG },
  { key: 'keyword', label: '关键词', kind: STRING, maxLen: 100 }
])

const fieldByKey = new Map(notificationFilterFields.map((f) => [f.key, f]))

// ---- Primitive parsers (mirror NotifyAdminListValidate rules) ---------------

// strict uint: a PHP-native int >= 0, or a digit-only string without leading
// zeros (except "0" itself). Returns the number, or null when "not set".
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

// string filter: trimmed, non-empty, mb_strlen semantics (Unicode code points,
// not UTF-16 code units), <= maxLen. Unlike the vod list filter, the notify
// admin list does NOT run FormatCharGuard on its query params — the v11 validate
// is a plain `max:N`; the server remains authoritative.
function parseString(raw, maxLen) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  if (v.length === 0 || Array.from(v).length > maxLen) return undefined
  return v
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
    default:
      return { ok: false, message: `${field.label} 类型未知: ${field.kind}` }
  }
  if (value === undefined) return { ok: false, message: `${field.label} 取值不合法` }
  return { ok: true, value }
}

// normalizeFilters takes the page's typed filter draft and returns the validated,
// server-shaped filter object (normalized values only; empty values omitted).
// Unknown keys are rejected so the page can never send a key the server 422s on.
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

// ---- Query validation (NotifyAdminListValidate + array_diff_key) ------------

// validateQuery mirrors the server-side validation of the raw GET query string.
// `query` values are the raw URL-string form. Only the six whitelisted keys are
// accepted; `page`/`per_page` carry the integer bounds; the four filters are
// validated against their descriptors.
export function validateQuery(query = {}) {
  const errors = []

  const page = parseUint(query.page ?? DEFAULT_PAGE, 1, PAGE_MAX)
  if (page === undefined) errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 之间的整数` })

  const perPage = parseUint(query.per_page ?? DEFAULT_PER_PAGE, 1, MAX_PER_PAGE)
  if (perPage === undefined) {
    errors.push({ field: 'per_page', message: `per_page 必须在 1 到 ${MAX_PER_PAGE} 之间` })
  }

  for (const key of Object.keys(query)) {
    if (key === 'page' || key === 'per_page') continue
    const field = fieldByKey.get(key)
    if (!field) {
      errors.push({ field: key, message: `未知筛选字段: ${key}` })
      continue
    }
    const res = validateFilterValue(field, query[key])
    if (!res.ok) errors.push({ field: key, message: res.message })
  }

  return { ok: errors.length === 0, errors }
}

// ---- Request query building --------------------------------------------------

// buildQuery validates the current page state and produces the GET query params
// for /admin/notifications. Only submitted filter fields are included; page and
// per_page are always present. There is no `order`/`repeat` param — the server
// fixes the ordering at created_at DESC, id DESC.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, filters = {} } = {}) {
  const { filters: normalized, errors } = normalizeFilters(filters)
  if (errors.length) return { ok: false, query: null, errors }

  const shape = { page, per_page: perPage }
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
// denial, not a generic business failure. The notify list requires `notify.read`.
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
      // 401 already redirects to login inside the shared request layer.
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

// isReadLabel maps the formatAdmin boolean `is_read` to display text.
export function isReadLabel(value) {
  return value === true || value === 1 || value === '1' ? '已读' : '未读'
}

// broadcastLabel maps the formatAdmin boolean `is_broadcast` (user_id === 0)
// to display text.
export function broadcastLabel(value) {
  return value === true || value === 1 || value === '1' ? '广播' : '定向'
}

// formatErrorTitle composes the alert title shown in the error state. The GVA
// management envelope carries the human-readable text in `msg`, mapped onto
// `error.message` by the parsers; there is no trace_id on this envelope.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
