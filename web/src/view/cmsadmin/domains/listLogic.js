// CMS admin domains list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/domains` (v11 `app/admin/controller/
// Domain.php::index()` + `DomainService::list()/format()`, trace V14324,
// 05-ssr.md A1). The endpoint accepts only the pagination keys `page`/
// `per_page` (any other query key is 422 `validation_failed` via
// `array_diff_key`), validated by `Pagination` (page ∈ [1, 1e9], per_page ∈
// [1, 100], defaults 1/20), and returns one row per domain binding with the 6
// whitelisted columns below.
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose
// envelope is `{code, data, msg}` (code===0 success, code===7 error) — see
// `docs/reference/raw/gva.md`: "在管理端 adapter 映射，不混成一个信封". The
// v11 shared `{status,error,message,trace_id}` envelope is the *frontend*
// /public-API shape and must NOT be mixed in here. The `data` payload mirrors
// v11 `ApiResponse::paginated`:
// `{items: [...], pagination: {page, per_page, total, total_pages}}`.
//
// Everything is injectable and pure data so the list can be driven and tested
// with node:test without the network, a real store or Element Plus. No domain
// data is fabricated anywhere in this module.

// ---- Pagination contract (app/common/validate/Pagination.php) ---------------

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 domain.status semantics (05-ssr.md A1): 0 禁用 / 1 正常.
export const STATUS_DISABLED = 0
export const STATUS_ENABLED = 1

// v11 DomainService::BIND_TYPES — the four allowed bind_type values, mirrored
// from server/service/ssr/seo/canonical_domain.go (BindTypeSite/Mobile/Type/
// Topic). The resolver gives each a distinct scope: site 收首页+type+vod,
// type 收该分类, topic 仅该专题, mobile 不参与 sitemap.
export const BIND_TYPE_SITE = 'site'
export const BIND_TYPE_MOBILE = 'mobile'
export const BIND_TYPE_TYPE = 'type'
export const BIND_TYPE_TOPIC = 'topic'

export const BIND_TYPES = Object.freeze([
  BIND_TYPE_SITE,
  BIND_TYPE_MOBILE,
  BIND_TYPE_TYPE,
  BIND_TYPE_TOPIC
])

// Domain list row shape (DomainService::format). Listed so the page and tests
// share one source of truth for the field names; any other column is never
// invented by the normalizer. bind_id is nullable (v11 format casts it to
// null when the stored value is null).
export const DOMAIN_FIELDS = Object.freeze([
  'id',
  'domain',
  'bind_type',
  'bind_id',
  'status',
  'sort'
])

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go) and
// the coarse-point denial text (server/api/v1/cmsadmin/*.go writeError). A
// code===7 response on HTTP 200 with this message and no machine code is a
// permission denial, not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers -------------------------------------------------------

const isInteger = (v) => Number.isInteger(v)

const asString = (v) => {
  if (typeof v === 'string') return v
  if (v === null || v === undefined) return ''
  return String(v)
}

const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

// toPositiveInt returns v as a positive integer, or null when it is not one.
// The page drives pagination with numbers (el-pagination), but the tests and a
// defensive caller may pass digit-only strings; anything else is invalid (the
// server would 422 on it).
function toPositiveInt(v) {
  if (isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// ---- Row normalization -------------------------------------------------------

// normalizeDomain maps one server row to typed fields with safe defaults, so a
// missing/null server field can never crash the table renderer, and unknown
// columns (e.g. created_at) are never surfaced. bind_id stays null when the
// server sends null (site/mobile with no bound site); the template renders
// that as a dash. Returns null for a non-object row so callers can drop
// malformed entries.
export function normalizeDomain(row) {
  if (!row || typeof row !== 'object') return null
  const status = asInt(row.status)
  const bindType = asString(row.bind_type)
  const rawBindId = row.bind_id
  const bindId = rawBindId === null || rawBindId === undefined ? null : asInt(rawBindId)
  return {
    id: asInt(row.id),
    domain: asString(row.domain),
    bind_type: bindType,
    bindTypeLabel: bindTypeLabel(bindType),
    bind_id: bindId,
    status,
    statusLabel: statusLabel(status),
    sort: asInt(row.sort)
  }
}

// bindTypeLabel maps the v11 bind_type enum to display text.
export function bindTypeLabel(bindType) {
  switch (bindType) {
    case BIND_TYPE_SITE:
      return '站点'
    case BIND_TYPE_MOBILE:
      return '移动'
    case BIND_TYPE_TYPE:
      return '分类'
    case BIND_TYPE_TOPIC:
      return '专题'
    default:
      return '未知'
  }
}

// statusLabel maps v11 domain.status to display text.
export function statusLabel(status) {
  const s = Number(status)
  if (s === STATUS_ENABLED) return '正常'
  if (s === STATUS_DISABLED) return '禁用'
  return '未知'
}

// ---- Query building (page/per_page whitelist) -------------------------------

// buildQuery validates the page/per_page inputs against the contract and
// returns the wire shape. It only ever emits the two whitelisted keys, so a
// stray key can never be sent (the server would 422 on it).
//
// Returns { ok: true, query: { page, per_page }, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE } = {}) {
  const errors = []

  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  }

  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  }

  if (errors.length) return { ok: false, query: null, errors }

  return { ok: true, query: { page: p, per_page: pp }, errors: [] }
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
  const items = data.items.map(normalizeDomain).filter((row) => row !== null)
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
        perPage: DEFAULT_PER_PAGE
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

// formatErrorTitle composes the alert title shown in the error state. The GVA
// management envelope carries the human-readable text in `msg`, mapped onto
// `error.message` by the parsers; there is no trace_id on this envelope.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
