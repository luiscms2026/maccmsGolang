// CMS admin roles list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/roles` (V19576, domain 03-catalog.md A3 /
// reference/raw/routes.tsv:139), built from the PHP reference:
//   - app/common/validate/RoleListValidate.php   page/per_page/vod_id/recycle
//   - app/common/service/RoleListFilter.php      status/level/pic/wd/recycle
//   - app/common/service/RoleService.php::list   item shape + order + vod link
//   - app/common/util/ApiResponse.php::paginated {items, pagination}
//
// Here "role" is the catalog 影视角色 (v10 `mac_role`), NOT the admin
// permission role. The list endpoint has NO `order`/`repeat` params: when
// `vod_id` is supplied the rows come back `sort ASC, id ASC` (a film's
// display order), otherwise `updated_at DESC, id DESC` (RoleService::list).
//
// The management endpoint runs behind the GVA interceptor
// (server/model/common/response + web/src/utils/request.js), whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error). The v11 shared
// envelope `{status,error,message,trace_id}` is the *frontend* /public-API shape
// and must NOT be mixed in here (docs/reference/raw/gva.md: "在管理端 adapter
// 映射，不混成一个信封"). Everything is injectable and pure data so the list
// can be driven and tested without the network, a real store or Element Plus.
// No role data is fabricated anywhere in this module.

// ---- Query-shape constants (RoleListValidate) --------------------------------

export const ROLE_LIST_ENDPOINT = '/admin/roles'

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
// RoleListValidate only bounds page with `egt:1` (no upper bound); the admin
// adapter caps it at the GVA Pagination::PAGE_MAX to keep the offset safe.
export const PAGE_MAX = 1000000000

// `pic` filter enum (RoleListFilter::enumOrNull pic ∈ {empty,external,sync_failed}).
export const PIC_OPTIONS = Object.freeze(['empty', 'external', 'sync_failed'])

// `wd` max length in characters (RoleListFilter::stringOrNull(wd, 100)).
export const WD_MAX_LENGTH = 100

// ---- Filter field descriptors (RoleListFilter::ALLOWED_KEYS) -----------------

const UINT = 'uint'
const FLAG = 'flag'
const STRING = 'string'
const ENUM = 'enum'
const BOOL = 'bool'

// Full filter field set, mirroring the RoleListFilter value object (status /
// level / pic / wd / recycle — note `type_id` is intentionally ABSENT: the
// `role` table has no such column). `kind` drives validation; `min`/`max`/
// `maxLen`/`options` carry the per-field constraints. Values absent from a
// draft are treated as "not submitted" and omitted from the query.
export const roleFilterFields = Object.freeze([
  { key: 'status', label: '状态', kind: FLAG },
  { key: 'level', label: '等级', kind: UINT, min: 0, max: 9 },
  { key: 'pic', label: '图片', kind: ENUM, options: PIC_OPTIONS },
  { key: 'wd', label: '关键词', kind: STRING, maxLen: WD_MAX_LENGTH },
  { key: 'recycle', label: '回收站', kind: BOOL }
])

const fieldByKey = new Map(roleFilterFields.map((f) => [f.key, f]))

// ---- Primitive parsers (mirror RoleListFilter static factories) --------------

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

function parseEnum(raw, options) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw !== 'string' || !options.includes(raw)) return undefined
  return raw
}

// boolFlag (`recycle`) only accepts 1/'1'/0/'0' on the wire. We normalize every
// boolean value to the string form '1'/'0' so axios serializes it as
// `recycle=1` / `recycle=0` instead of `recycle=true` / `recycle=false`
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
    case ENUM:
      value = parseEnum(raw, field.options)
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

// ---- Query validation (RoleListValidate + RoleListFilter) --------------------

// validateQuery mirrors the server-side validation of the raw GET query string:
// `page`/`per_page`/`vod_id` from RoleListValidate, plus every filter field
// from RoleListFilter. `query` values are the raw URL-string form.
export function validateQuery(query = {}) {
  const errors = []

  const page = parseUint(query.page ?? DEFAULT_PAGE, 1, PAGE_MAX)
  if (page === undefined) errors.push({ field: 'page', message: 'page 必须是大于等于 1 的整数' })

  const perPage = parseUint(query.per_page ?? DEFAULT_PER_PAGE, 1, MAX_PER_PAGE)
  if (perPage === undefined) {
    errors.push({ field: 'per_page', message: `per_page 必须在 1 到 ${MAX_PER_PAGE} 之间` })
  }

  // vod_id is a separate top-level param (strict positive int), not a filter key.
  if (query.vod_id !== undefined && query.vod_id !== '') {
    const n = parseStrictUint(query.vod_id)
    if (n === undefined || n === 0) {
      errors.push({ field: 'vod_id', message: 'vod_id 必须是正整数' })
    }
  }

  for (const key of Object.keys(query)) {
    if (['page', 'per_page', 'vod_id'].includes(key)) continue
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
// for /admin/roles. Only submitted filter fields are included; page/per_page
// are always present. `vod_id` (strict positive int) is emitted only when
// set; boolean `recycle` is emitted in its wire form ('1'/'0'), never as a JS
// boolean.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, vodId = '', filters = {} } = {}) {
  const { filters: normalized, errors } = normalizeFilters(filters)
  if (errors.length) return { ok: false, query: null, errors }

  const shape = {
    page,
    per_page: perPage
  }
  const check = validateQuery(shape)
  if (!check.ok) return { ok: false, query: null, errors: check.errors }

  const query = { ...shape, ...normalized }

  // vod_id is validated separately (not part of normalizeFilters' field map).
  if (vodId !== null && vodId !== undefined && vodId !== '') {
    const n = parseStrictUint(vodId)
    if (n === undefined || n === 0) {
      return { ok: false, query: null, errors: [{ field: 'vod_id', message: 'vod_id 必须是正整数' }] }
    }
    query.vod_id = n
  }

  return { ok: true, query, errors: [] }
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
        vodId: '',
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

// statusLabel maps role.status (0/1) to display text.
export function statusLabel(status) {
  const s = Number(status)
  if (s === 1) return '启用'
  if (s === 0) return '禁用'
  return String(status)
}

// picLabel maps the pic filter enum value to a short display label.
export function picLabel(pic) {
  const map = {
    empty: '无图',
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
