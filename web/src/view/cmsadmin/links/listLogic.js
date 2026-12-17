// CMS admin friend-link list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/links` (v11 `app/admin/controller/Link.php::
// index()` + `LinkService::list()/format()`, trace V13300, 03-catalog.md A4).
// The endpoint accepts only the four whitelisted query keys `status`/`wd`/
// `page`/`per_page` (any other key is 422 `validation_failed` via
// `array_diff_key`), validated by `LinkListValidate` + `Pagination`
// (page ∈ [1, 1e9], per_page ∈ [1, 100], defaults 1/20; status ∈ {0,1};
// wd ≤ 100 chars, a `name`/`url` contains match with `%`/`_`/`\` literal),
// and returns one row per link with the 7 whitelisted columns below.
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose
// envelope is `{code, data, msg}` (code===0 success, code===7 error) — see
// `docs/reference/raw/gva.md`: "在管理端 adapter 映射，不混成一个信封". The
// v11 shared `{status,error,message,trace_id}` envelope is the *frontend*
// /public-API shape and must NOT be mixed in here. The `data` payload mirrors
// v11 `ApiResponse::paginated` (and the existing classes/openapp adapters):
// `{items: [...], pagination: {page, per_page, total, total_pages}}`.
//
// Everything is injectable and pure data so the list can be driven and tested
// with node:test without the network, a real store or Element Plus. No link
// data is fabricated anywhere in this module.

// ---- Pagination contract (app/common/validate/Pagination.php) ---------------

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 link.status semantics (03-catalog.md A4): 0 禁用 / 1 正常.
export const STATUS_DISABLED = 0
export const STATUS_ENABLED = 1

// v11 link.type semantics (app/common/service/LinkService.php:244 and
// admin-ui/src/api/link.ts, issue #1322): the link *form*, NOT a home/inner
// page position — 0 文字链接 / 1 图片链接 (the logo is only shown for type 1).
export const TYPE_TEXT = 0
export const TYPE_IMAGE = 1

// LinkListValidate: wd is a name/url contains match capped at 100 chars.
export const WD_MAX = 100

// Link list row shape (LinkService::format with the admin list projection).
// Listed so the page and tests share one source of truth for the field names;
// any other column is never invented by the normalizer.
export const LINK_FIELDS = Object.freeze([
  'id',
  'type',
  'name',
  'url',
  'logo',
  'sort',
  'status'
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

// toStatusNumber maps 0/1 (number or '0'/'1') to the integer status, and any
// other value to null. A null/empty filter value means "no filter" (handled by
// the caller), while a non-empty non-{0,1} value is an invalid filter.
function toStatusNumber(v) {
  if (v === STATUS_DISABLED || v === STATUS_ENABLED) return v
  if (v === '0') return STATUS_DISABLED
  if (v === '1') return STATUS_ENABLED
  return null
}

// ---- Row normalization -------------------------------------------------------

// normalizeLink maps one server row to typed fields with safe defaults, so a
// missing/null server field can never crash the table renderer, and unknown
// columns (e.g. created_at / password) are never surfaced. Returns null for a
// non-object row so callers can drop malformed entries.
export function normalizeLink(row) {
  if (!row || typeof row !== 'object') return null
  const type = asInt(row.type)
  const status = asInt(row.status)
  return {
    id: asInt(row.id),
    type,
    typeLabel: typeLabel(type),
    name: asString(row.name),
    url: asString(row.url),
    logo: asString(row.logo),
    sort: asInt(row.sort),
    status,
    statusLabel: statusLabel(status)
  }
}

// typeLabel maps v11 link.type to display text (0 文字链接 / 1 图片链接).
export function typeLabel(type) {
  const t = Number(type)
  if (t === TYPE_TEXT) return '文字链接'
  if (t === TYPE_IMAGE) return '图片链接'
  return '未知'
}

// statusLabel maps v11 link.status to display text.
export function statusLabel(status) {
  const s = Number(status)
  if (s === STATUS_ENABLED) return '正常'
  if (s === STATUS_DISABLED) return '禁用'
  return '未知'
}

// ---- Query building (page/per_page/status/wd whitelist) ----------------------

// buildQuery validates the inputs against the contract and returns the wire
// shape. It only ever emits the four whitelisted keys, so a stray key can never
// be sent (the server would 422 on it). `status` is omitted when null/empty
// ("all") and `wd` is omitted when empty after trim, mirroring the v11
// controller that only filters on explicitly provided values.
//
// Returns { ok: true, query: {page, per_page, [status], [wd]}, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({
  page = DEFAULT_PAGE,
  perPage = DEFAULT_PER_PAGE,
  status = null,
  wd = ''
} = {}) {
  const errors = []
  const query = {}

  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  } else {
    query.page = p
  }

  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  } else {
    query.per_page = pp
  }

  // status filter: absent/empty → no filter; 0/1 → emit; anything else 422.
  if (status !== null && status !== undefined && status !== '') {
    const s = toStatusNumber(status)
    if (s === null) {
      errors.push({ field: 'status', message: 'status 只能是 0 或 1' })
    } else {
      query.status = s
    }
  }

  // wd keyword filter: empty after trim → no filter; >WD_MAX chars 422.
  if (wd !== null && wd !== undefined) {
    const w = typeof wd === 'string' ? wd.trim() : String(wd)
    if (w !== '') {
      if (w.length > WD_MAX) {
        errors.push({ field: 'wd', message: `wd 长度不能超过 ${WD_MAX}` })
      } else {
        query.wd = w
      }
    }
  }

  if (errors.length) return { ok: false, query: null, errors }

  return { ok: true, query, errors: [] }
}

// ---- Response envelope (GVA management envelope) -----------------------------

// The shared request layer (web/src/utils/request.js) resolves a successful GVA
// response to `response.data` — i.e. `{code:0, data, msg}` — and rejects (axios
// rejection) on non-2xx statuses with `error.response.data` = `{code:7, data, msg}`.
// A code!==0 body on a 2xx response is resolved (not rejected) by the layer to
// `{code:7, data, msg}`. The normalized result is always one of:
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
  const items = data.items.map(normalizeLink).filter((row) => row !== null)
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
        perPage: DEFAULT_PER_PAGE,
        status: null,
        wd: ''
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
