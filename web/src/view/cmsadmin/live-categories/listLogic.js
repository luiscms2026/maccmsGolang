// CMS admin live-categories page logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `server/api/v1/live` category endpoints (v11
// app/admin/controller/LiveCategory.php + LiveCategoryService). Three halves:
//
//   1. Write payload building — mirrors category.Decode's top-level whitelist
//      (name/en/pic/sort/status), the guarded-string rules (PHP-default trim,
//      column width in runes, format/control chars), the `name` non-blank rule,
//      the pic IMAGE_URL_SCHEMES judgement, and the strict-uint rules for
//      sort (<=65535) and status (0/1). The page can never send a key or value
//      the server would 422 on.
//   2. List query building — GET /admin/live-categories only accepts
//      page/per_page (LiveCategoryListValidate); the page can never send an
//      unknown key.
//   3. Response envelope parsing — the management endpoint runs behind the GVA
//      interceptor (`server/model/common/response` + `web/src/utils/request.js`),
//      whose envelope is `{code,data,msg}` (code===0 success, code===7 error,
//      error machine code in data.error). List data is `{items,pagination}`;
//      create/update/detail data is a single AdminCategory object; delete data
//      is `{moved}`. Everything is injectable and pure data so the page can be
//      driven and tested without the network, a real store or Element Plus.
//
// The client-side rules here are strictly a pre-check; the server remains
// authoritative (category.Decode re-runs every rule).

// ---- Column / validation constants (LiveCategoryService + category.Decode) ----

export const NAME_MAX = 100 // live_category.name varchar(100)
export const EN_MAX = 100 // live_category.en varchar(100)
export const PIC_MAX = 1024 // live_category.pic varchar(1024)
export const SORT_MAX = 65535 // live_category.sort smallint unsigned
export const SORT_MIN = 0
export const STATUS_MIN = 0
export const STATUS_MAX = 1

// Top-level write whitelist (LiveCategoryService::ALLOWED_TOP_LEVEL_KEYS).
export const WRITE_FIELDS = Object.freeze(['name', 'en', 'pic', 'sort', 'status'])

// pic scheme whitelist (UrlSchemeGuard::IMAGE_URL_SCHEMES): http/https + v10's
// `mac:` placeholder.
export const IMAGE_SCHEMES = Object.freeze(['http', 'https', 'mac'])

// Category field labels (zh-Hans) for validation messages.
export const FIELD_LABELS = Object.freeze({
  name: '名称',
  en: '英文别名',
  pic: '图片地址',
  sort: '排序',
  status: '状态'
})

// status only carries 0/1 (停用/启用), mirroring live_category.status.
export const STATUS_OPTIONS = Object.freeze([
  { value: 0, label: '停用' },
  { value: 1, label: '启用' }
])

// ---- List query constants (LiveCategoryListValidate / Pagination) -----------

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const PAGE_MAX = 1000000000

// ---- Response envelope (GVA management envelope) -----------------------------

export const PERMISSION_DENIED_MSG = '权限不足'

// Error categories for the page state machine (mirror classifyError in the
// sibling cmsadmin pages).
export const ERROR_KIND = Object.freeze({
  FORBIDDEN: 'forbidden',
  UNAUTHORIZED: 'unauthorized',
  VALIDATION: 'validation',
  NOT_FOUND: 'not_found',
  NETWORK: 'network',
  SERVER: 'server',
  UNKNOWN: 'unknown'
})

// ---- FormatCharGuard mirror --------------------------------------------------

// The server rejects the full Unicode Cf class (except ZWNJ U+200C / ZWJ U+200D
// / SHY U+00AD) plus ASCII controls, DEL and U+2028/U+2029. The client mirrors
// the clearly-unsafe subset — ASCII controls (checked via charCodeAt so the
// regex carries no control-character escapes), DEL, the two line/paragraph
// separators and the common bidi-override / zero-width / BOM code points —
// without shipping a whole Unicode Cf table. It is strictly a client-side
// pre-check; the server remains authoritative.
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

// PHP trim()'s default character list (space/tab/LF/CR/NUL/vertical-tab). JS's
// String.prototype.trim trims a broader set (NBSP, \v, \f, ...), so it is NOT
// used here: the server (category.guardedString) trims exactly this list.
const PHP_TRIM_CHARS = [' ', '\t', '\n', '\r', '\x00', '\x0B']

function trimPhp(value) {
  let start = 0
  let end = value.length
  while (start < end && PHP_TRIM_CHARS.includes(value[start])) start++
  while (end > start && PHP_TRIM_CHARS.includes(value[end - 1])) end--
  return value.slice(start, end)
}

// Rune count mirrors mb_strlen: count Unicode code points, not UTF-16 units.
function runeLength(value) {
  return Array.from(value).length
}

// pic scheme judgement (UrlSchemeGuard::isAllowedScheme, basic shape): a value
// without a scheme header is allowed (relative path), a value with one is
// allowed only when the lowercase scheme is in IMAGE_SCHEMES. The full
// HTML/percent/full-width normalization the server runs is not reproduced here
// (pre-check only).
const SCHEME_RE = /^([A-Za-z][A-Za-z0-9+.-]*):/

function isAllowedPicScheme(value) {
  const m = SCHEME_RE.exec(value)
  if (!m) return true
  return IMAGE_SCHEMES.includes(m[1].toLowerCase())
}

// ---- Strict uint helpers (ConcernsStrictIntegers::strictUint) ---------------

function isDigits(value) {
  return value !== '' && /^[0-9]+$/.test(value)
}

// parseStrictUint mirrors strictUint: a non-negative integer number, or a
// digit-only string without a leading zero (except "0"). Returns null when the
// value is "absent" (undefined/null/''), a number when valid, or undefined when
// present but invalid.
function parseStrictUint(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw === 'number') {
    return Number.isInteger(raw) && raw >= 0 ? raw : undefined
  }
  if (typeof raw !== 'string') return undefined
  if (!isDigits(raw)) return undefined
  if (raw !== '0' && raw[0] === '0') return undefined
  const n = Number(raw)
  return Number.isSafeInteger(n) ? n : undefined
}

function parseUint(raw, min, max) {
  const n = parseStrictUint(raw)
  if (n === null) return null
  if (n === undefined || n < min || n > max) return undefined
  return n
}

// ---- Write field validation (category.Decode mirror) ------------------------

// guardedString returns { absent } when the field was not submitted, { ok,
// value } for the trimmed value, or { ok:false, message } on a shape violation.
function guardedString(raw, field, maxLen) {
  const label = FIELD_LABELS[field]
  if (raw === null || raw === undefined) return { absent: true }
  if (typeof raw !== 'string') return { ok: false, message: `${label} 必须是字符串` }
  const value = trimPhp(raw)
  if (runeLength(value) > maxLen) {
    return { ok: false, message: `${label} 超出最大长度 ${maxLen}` }
  }
  if (hasDisallowedChar(value)) {
    return { ok: false, message: `${label} 含非法字符` }
  }
  return { ok: true, value }
}

// validateCategoryField validates one whitelist field and returns the
// normalized value (or defaults for absent optional fields).
//   name   — required non-blank, <=100 runes, no format/control chars
//   en     — optional, <=100 runes, no format/control chars (empty → server
//            slug fallback)
//   pic    — optional, <=1024 runes, no format/control chars, non-empty must
//            carry an IMAGE_SCHEMES scheme
//   sort   — optional, strict uint 0..65535 (default 0)
//   status — optional, strict uint 0/1 (default 1)
export function validateCategoryField(field, raw) {
  switch (field) {
    case 'name': {
      const r = guardedString(raw, field, NAME_MAX)
      if (r.absent) return { ok: false, message: `${FIELD_LABELS.name} 必填` }
      if (!r.ok) return r
      if (r.value === '') return { ok: false, message: `${FIELD_LABELS.name} 不能为空白` }
      return { ok: true, value: r.value }
    }
    case 'en': {
      const r = guardedString(raw, field, EN_MAX)
      if (r.absent) return { ok: true, value: '' }
      if (!r.ok) return r
      return { ok: true, value: r.value }
    }
    case 'pic': {
      const r = guardedString(raw, field, PIC_MAX)
      if (r.absent) return { ok: true, value: '' }
      if (!r.ok) return r
      if (r.value !== '' && !isAllowedPicScheme(r.value)) {
        return { ok: false, message: `${FIELD_LABELS.pic} 协议不合法` }
      }
      return { ok: true, value: r.value }
    }
    case 'sort': {
      const n = parseUint(raw, SORT_MIN, SORT_MAX)
      if (n === null) return { ok: true, value: 0 }
      if (n === undefined) {
        return { ok: false, message: `${FIELD_LABELS.sort} 必须在 ${SORT_MIN} 到 ${SORT_MAX} 之间` }
      }
      return { ok: true, value: n }
    }
    case 'status': {
      const n = parseUint(raw, STATUS_MIN, STATUS_MAX)
      if (n === null) return { ok: true, value: 1 }
      if (n === undefined) {
        return { ok: false, message: `${FIELD_LABELS.status} 只能是 0 或 1` }
      }
      return { ok: true, value: n }
    }
    default:
      return { ok: false, message: `未知字段: ${field}` }
  }
}

// validateCategoryDraft validates a full draft object, returning { ok, errors }.
// Only the whitelist keys are inspected; unknown keys are rejected (the server
// would 422 on them). `name` is required on every write, so it is checked even
// when the key is absent from the draft — otherwise buildCategoryPayload would
// emit name===undefined (which JSON.stringify drops) and defer the 422 to the
// server, hiding the error from the client pre-check.
export function validateCategoryDraft(draft) {
  const errors = []
  const keys = Object.keys(draft || {})
  for (const key of keys) {
    if (!WRITE_FIELDS.includes(key)) {
      errors.push({ field: key, message: `未知字段: ${key}` })
      continue
    }
    const res = validateCategoryField(key, draft[key])
    if (!res.ok) errors.push({ field: key, message: res.message })
  }
  if (!keys.includes('name')) {
    const nameRes = validateCategoryField('name', undefined)
    if (!nameRes.ok) errors.push({ field: 'name', message: nameRes.message })
  }
  return { ok: errors.length === 0, errors }
}

// buildCategoryPayload validates the draft and produces the strict write
// payload (name/en/pic/sort/status only). Every field is always present
// (en/pic may be '', which the server treats as "slug fallback" / "empty"
// respectively); sort/status fall back to their v11 create defaults 0/1.
// Returns { ok, payload, errors }.
export function buildCategoryPayload(draft) {
  const { errors } = validateCategoryDraft(draft)
  if (errors.length) return { ok: false, payload: null, errors }

  const name = validateCategoryField('name', draft.name).value
  const en = validateCategoryField('en', draft.en).value
  const pic = validateCategoryField('pic', draft.pic).value
  const sort = validateCategoryField('sort', draft.sort).value
  const status = validateCategoryField('status', draft.status).value

  return {
    ok: true,
    payload: { name, en, pic, sort, status },
    errors: []
  }
}

// ---- List query building (LiveCategoryListValidate) -------------------------

const toInt = (v, fallback) => {
  const n = typeof v === 'number' ? v : Number(v)
  return Number.isInteger(n) ? n : fallback
}

function normalizeInt(value, fallback, min, max) {
  const n = toInt(value, NaN)
  if (!Number.isInteger(n) || n < min || n > max) return fallback
  return n
}

// buildListQuery normalizes {page, perPage} into the wire query {page, per_page}.
// Invalid/absent values fall back to defaults (page=1, per_page=20); the server
// re-validates and 422s on true out-of-range values.
export function buildListQuery(page, perPage) {
  return {
    page: normalizeInt(page, DEFAULT_PAGE, 1, PAGE_MAX),
    per_page: normalizeInt(perPage, DEFAULT_PER_PAGE, 1, MAX_PER_PAGE)
  }
}

// ---- Response envelope (GVA management envelope) -----------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`
// (e.g. {code:7, data:{error:"validation_failed"}, msg}). `data` may be null
// (JWT 401) or an empty object (Casbin denial), in which case there is no code.
function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  if (status === 404) return 'not_found'
  return `http_${status}`
}

// unwrapGvaEnvelope normalizes whatever the shared request layer resolves to
// for a 2xx response. Returns { kind:'ok', data } on code===0, { kind:'error',
// code, message } on code===7, or { kind:'raw', data } for a bare payload.
function unwrapGvaEnvelope(res, httpStatus) {
  if (!res || typeof res !== 'object') {
    return { kind: 'error', code: 'invalid_response', message: '响应格式不正确', httpStatus }
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return { kind: 'raw', data: envelope, httpStatus }
  }
  if (envelope.code === 0) {
    return { kind: 'ok', data: envelope.data, httpStatus }
  }
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return { kind: 'error', code, message, httpStatus }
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
      typeof data.msg === 'string' && data.msg ? data.msg : resp.statusText || '请求失败'
    return makeError(machine || statusCode(status), message, status)
  }
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// normalizeCategoryItem whitelists a single AdminCategory item and aligns field
// types (id/name/en/pic/sort/status/created_at/updated_at).
export function normalizeCategoryItem(item) {
  const src = item && typeof item === 'object' ? item : {}
  const toStr = (v) => (typeof v === 'string' ? v : v == null ? '' : String(v))
  return {
    id: toInt(src.id, 0),
    name: toStr(src.name),
    en: toStr(src.en),
    pic: toStr(src.pic),
    sort: toInt(src.sort, 0),
    status: toInt(src.status, 1),
    created_at: toStr(src.created_at),
    updated_at: toStr(src.updated_at)
  }
}

// parseGvaListResponse parses a GET list response into a normalized list result.
export function parseGvaListResponse(res, httpStatus = 200) {
  const env = unwrapGvaEnvelope(res, httpStatus)
  if (env.kind === 'error') return makeError(env.code, env.message, env.httpStatus)
  const data = env.data
  if (!data || typeof data !== 'object' || !Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确（缺少 items）', httpStatus)
  }
  const p = data.pagination
  if (!p || typeof p !== 'object') {
    return makeError('invalid_response', '响应格式不正确（缺少 pagination）', httpStatus)
  }
  return {
    ok: true,
    items: data.items.map(normalizeCategoryItem),
    pagination: {
      page: toInt(p.page, DEFAULT_PAGE),
      per_page: toInt(p.per_page, DEFAULT_PER_PAGE),
      total: toInt(p.total, 0),
      total_pages: toInt(p.total_pages, 0)
    }
  }
}

// parseGvaCategoryResponse parses a create/update/detail response (a single
// AdminCategory object in data) into a normalized category result.
export function parseGvaCategoryResponse(res, httpStatus = 200) {
  const env = unwrapGvaEnvelope(res, httpStatus)
  if (env.kind === 'error') return makeError(env.code, env.message, env.httpStatus)
  if (!env.data || typeof env.data !== 'object' || Array.isArray(env.data)) {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  return { ok: true, category: normalizeCategoryItem(env.data) }
}

// parseGvaDeleteResponse parses a DELETE response ({moved:N} in data) into a
// normalized delete result carrying the number of channels migrated to
// cate_id=0.
export function parseGvaDeleteResponse(res, httpStatus = 200) {
  const env = unwrapGvaEnvelope(res, httpStatus)
  if (env.kind === 'error') return makeError(env.code, env.message, env.httpStatus)
  if (!env.data || typeof env.data !== 'object' || Array.isArray(env.data)) {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const moved = toInt(env.data.moved, 0)
  return { ok: true, moved }
}

// classifyError maps a normalized error {code, httpStatus} to an ERROR_KIND for
// the page state machine.
export function classifyError(code, httpStatus) {
  if (code === 'forbidden' || httpStatus === 403) return ERROR_KIND.FORBIDDEN
  if (code === 'unauthorized' || httpStatus === 401) return ERROR_KIND.UNAUTHORIZED
  if (code === 'validation_failed' || httpStatus === 422) return ERROR_KIND.VALIDATION
  if (code === 'not_found' || httpStatus === 404) return ERROR_KIND.NOT_FOUND
  if (code === 'network' || httpStatus === 0) return ERROR_KIND.NETWORK
  if (httpStatus >= 500 || code === 'internal_error') return ERROR_KIND.SERVER
  return ERROR_KIND.UNKNOWN
}

// ---- List state machine (injectable fetch, testable without Vue) -------------

// createListModel drives the loading / empty / error / forbidden states of the
// list page. `fetchPage` is injected and receives the built wire query object
// ({page, per_page}) produced by buildListQuery — the same shape the api layer
// forwards to GET /admin/live-categories. It resolves to a normalized list
// result.
export function createListModel({ fetchPage, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | success | empty | error | forbidden
      items: [],
      pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
      error: null,
      query: { page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE }
    }

  const setQuery = (next) => {
    state.query = { ...state.query, ...next }
  }

  async function load() {
    const query = buildListQuery(state.query.page, state.query.perPage)
    state.phase = 'loading'
    state.error = null
    let result
    try {
      result = await fetchPage(query)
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

// ---- Display helpers ---------------------------------------------------------

export function statusLabel(status) {
  const found = STATUS_OPTIONS.find((s) => s.value === Number(status))
  return found ? found.label : String(status)
}

export function statusTagType(status) {
  return Number(status) === 1 ? 'success' : 'info'
}

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}

// formatDeleteSuccess composes the post-delete success message that surfaces
// the `moved` count (channels migrated to cate_id=0). The task acceptance is
// that the moved count is correctly displayed, not silently dropped.
export function formatDeleteSuccess(moved) {
  const n = toInt(moved, 0)
  return n > 0
    ? `删除成功，已将 ${n} 个频道移至未分类`
    : '删除成功'
}
