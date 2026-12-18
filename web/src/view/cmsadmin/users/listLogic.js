// CMS admin users (member) list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/users` (V25236, domain 08-member.md A.9 /
// reference/raw/routes.tsv:235), built from the PHP reference:
//   - app/admin/controller/User.php::index          page/per_page + filter keys
//   - app/common/service/AdminUserService.php::list ALLOWED_LIST_FILTER_KEYS +
//       USER_FIELDS / formatSummary item shape + effective_group_ids
//   - app/common/util/ApiResponse.php::paginated    {items, pagination}
//   - app/common/validate/Pagination.php            page 1..1e9, per_page 1..100
//
// The management endpoint runs behind the GVA interceptor
// (server/model/common/response + web/src/utils/request.js), whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error). The `data` payload is
// the v11 paginated shape `{items, pagination}` — NOT `{list, total}`. The v11
// shared envelope `{status,error,message,trace_id}` is the *frontend*
// /public-API shape and must NOT be mixed in here (docs/reference/raw/gva.md).
// Everything is injectable and pure data so the list can be driven and tested
// without the network, a real store or Element Plus. No member data is
// fabricated anywhere in this module — rows are the server DTO passed through.

export const USER_LIST_ENDPOINT = '/admin/users'

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
// Pagination::PAGE_MAX — page upper bound shared by all list endpoints.
export const PAGE_MAX = 1000000000

// v11 user.status semantics (08-member.md C): 0 待激活 / 1 正常 / 2 封禁.
export const STATUS_PENDING = 0
export const STATUS_NORMAL = 1
export const STATUS_BANNED = 2

// v11 AdminUserService::MAX_GROUP_ID — user_group.id is smallint unsigned.
export const MAX_GROUP_ID = 65535

// ---- Filter field descriptors (AdminUserService::ALLOWED_LIST_FILTER_KEYS) ---

const UINT = 'uint'
const STRING = 'string'

// Full filter field set mirroring AdminUserService::ALLOWED_LIST_FILTER_KEYS:
// name / nick_name / status / group_id / vip_end_from / vip_end_to /
// created_from / created_to. `kind` drives validation; `min`/`max` carry the
// integer bounds (status 0..2, group_id 1..65535). Values absent from a draft
// are treated as "not submitted" and omitted from the query. The date-range
// keys are strings here: the client only forwards the trimmed value and the
// server stays authoritative for DateTimeImmutable parsing and from<=to ordering.
export const userFilterFields = Object.freeze([
  { key: 'name', label: '账号', kind: STRING },
  { key: 'nick_name', label: '昵称', kind: STRING },
  { key: 'status', label: '状态', kind: UINT, min: 0, max: 2 },
  { key: 'group_id', label: '会员组', kind: UINT, min: 1, max: MAX_GROUP_ID },
  { key: 'vip_end_from', label: 'VIP到期起始', kind: STRING },
  { key: 'vip_end_to', label: 'VIP到期截止', kind: STRING },
  { key: 'created_from', label: '注册起始', kind: STRING },
  { key: 'created_to', label: '注册截止', kind: STRING }
])

const fieldByKey = new Map(userFilterFields.map((f) => [f.key, f]))

// ---- Primitive parsers (mirror ConcernsStrictIntegers + assertFilterString) --

// strict uint: PHP-native int >= 0, or a digit-only string without leading zeros
// (except "0" itself). Returns the number, null when "not set", undefined when
// invalid.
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

// parseFilterString mirrors AdminUserService::assertFilterString: must be a
// string, then trim. An empty/whitespace-only value is "not submitted" and is
// omitted (the server would treat it as no-op for name/nick_name anyway).
function parseFilterString(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  return v === '' ? null : v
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
    case STRING:
      value = parseFilterString(raw)
      break
    default:
      return { ok: false, message: `${field.label} 类型未知: ${field.kind}` }
  }
  if (value === undefined) return { ok: false, message: `${field.label} 取值不合法` }
  return { ok: true, value }
}

// normalizeFilters takes the page's typed filter draft (strings / numbers keyed
// by field name) and returns the validated, server-shaped filter object. Unknown
// keys are rejected so the page can never send a key the server would 422 on.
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

// ---- Query validation (Pagination + ALLOWED_LIST_FILTER_KEYS) ----------------

// validateQuery mirrors the server-side validation of the raw GET query string:
// `page`/`per_page` from Pagination, plus every filter field. `query` values are
// the raw URL-string form.
export function validateQuery(query = {}) {
  const errors = []

  const page = parseUint(query.page ?? DEFAULT_PAGE, 1, PAGE_MAX)
  if (page === undefined) {
    errors.push({ field: 'page', message: 'page 必须是大于等于 1 的整数' })
  }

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
// for /admin/users. Only submitted filter fields are included; page/per_page are
// always present. An invalid filter or pagination value is a local validation
// failure (never silently dropped), matching the server's 422 semantics.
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

// statusLabel maps user.status (0/1/2) to display text; unknown values surface
// the raw value rather than being invented.
export function statusLabel(status) {
  const s = Number(status)
  if (s === STATUS_NORMAL) return '正常'
  if (s === STATUS_PENDING) return '待激活'
  if (s === STATUS_BANNED) return '封禁'
  return String(status)
}

// statusTagType maps user.status to an el-tag type.
export function statusTagType(status) {
  const s = Number(status)
  if (s === STATUS_NORMAL) return 'success'
  if (s === STATUS_BANNED) return 'danger'
  if (s === STATUS_PENDING) return 'warning'
  return 'info'
}

// displayGroupIds mirrors v11 admin-ui data.vue `effective_group_ids ?? group_ids`
// (nullish coalescing, NOT "non-empty fallback"): an empty `effective_group_ids`
// array is authoritative and does not fall back to the raw `group_ids`. Both are
// arrays on the DTO; raw group ids are rendered because the group-name map comes
// from GET /admin/user-groups (a separate C1106 slice) — no names invented here.
export function displayGroupIds(row) {
  if (!row || typeof row !== 'object') return []
  const eff = Array.isArray(row.effective_group_ids) ? row.effective_group_ids : undefined
  const raw = Array.isArray(row.group_ids) ? row.group_ids : []
  return eff ?? raw
}

// formatErrorTitle composes the alert title shown in the error state. The GVA
// management envelope carries the human-readable text in `msg`, mapped onto
// `error.message` by the parsers; there is no trace_id on this envelope.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
