// CMS admin search-logs list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of the D04 admin search-log slice
// (server/api/v1/search/admin/searchlog.go):
//
//	GET  /admin/search-logs             search_log.read    — read-only paginated
//	    list of search_query_log rows, optional keyword/mid exact filters, id DESC,
//	    mirroring v11 SearchLog::index / SearchService::adminListLog (trace V21496).
//	POST /admin/search-logs/refresh-hot search_log.refresh — drain the buffer into
//	    the table and invalidate the hot-words cache, returning
//	    {locked, batches, rows, aborted} (trace V21550).
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error). The `data` payload of the
// list mirrors v11 ApiResponse::paginated:
// `{items: [...], pagination: {page, per_page, total, total_pages}}`. The refresh
// payload is the v11 refreshHotWords() return shape `{locked, batches, rows,
// aborted}` (the Go FlushResult's StuckUncleaned diagnostic is deliberately not
// serialized, so it is never read here either).
//
// Everything is injectable and pure data so the list and the refresh action can
// be driven and tested with node:test without the network, a real store or
// Element Plus. No search-log data is fabricated anywhere in this module.

// ---- Contract constants ------------------------------------------------------

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const PAGE_MAX = 1000000000

// v11 SearchLogListValidate keyword bound (app/common/validate/SearchLogListValidate.php):
// keyword is max 128 characters, counted in Unicode code points (Go
// utf8.RuneCountInString), not UTF-16 code units.
export const KEYWORD_MAX_LEN = 128

// v11 mid values for search_query_log (04-search.md B): 0 is the module=all
// extension value; 1/2/3/8/9/11/12 are the content-domain ids. The table row's
// mid is shown as-is for unknown values (never silently relabelled).
export const MID_LABELS = Object.freeze({
  0: '全部',
  1: '影片',
  2: '文章',
  3: '专题',
  8: '演员',
  9: '角色',
  11: '网站',
  12: '漫画'
})

// Filter options for the mid selector: clear (no filter) is the empty state;
// 0 is a real stored value ("module all"), distinct from "no filter".
export const MID_FILTER_OPTIONS = Object.freeze(
  Object.entries(MID_LABELS).map(([value, label]) => ({
    value: Number(value),
    label
  }))
)

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go) and the
// coarse-point denial text (server/api/v1/search/admin/searchlog.go writeError).
// A code===7 response on HTTP 200 with this message and no machine code is a
// permission denial, not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers --------------------------------------------------------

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

const asBool = (v) => v === true

// runeCount counts Unicode code points (matching Go utf8.RuneCountInString), so
// a keyword full of CJK-extension-B / emoji characters is counted by code
// point, not by UTF-16 surrogate pairs.
export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// toPositiveInt returns v as a positive integer, or null when it is not one.
function toPositiveInt(v) {
  if (isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// toMid maps the mid filter input to a non-negative integer, null (no filter),
// or undefined (invalid). 0 is a real value, distinct from null.
function toMid(v) {
  if (v === null || v === undefined || v === '') return null
  if (typeof v === 'number' && isInteger(v) && v >= 0) return v
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    if (Number.isSafeInteger(n) && n >= 0) return n
  }
  return undefined
}

// ---- Row normalization ---------------------------------------------------------

// normalizeRow maps one server log row ({id, user_id, mid, keyword, lang,
// created_at}) to typed fields with safe defaults, so a missing/null field can
// never crash the table renderer, and unknown columns are never surfaced.
// Returns null for a non-object row.
export function normalizeRow(row) {
  if (!row || typeof row !== 'object') return null
  const mid = asInt(row.mid)
  return {
    id: asInt(row.id),
    userId: asInt(row.user_id),
    mid,
    midLabel: midLabel(mid),
    keyword: asString(row.keyword),
    lang: asString(row.lang),
    // created_at is a pre-rendered 'Y-m-d H:i:s' string, or null (NULL column).
    createdAt: row.created_at === null || row.created_at === undefined
      ? ''
      : asString(row.created_at)
  }
}

// midLabel maps a search_query_log mid to display text; unknown values are
// shown as the raw number so a new domain id is never mislabelled.
export function midLabel(mid) {
  const n = Number(mid)
  if (!Number.isFinite(n)) return '-'
  const label = MID_LABELS[n]
  return label !== undefined ? label : String(n)
}

// ---- Query building ------------------------------------------------------------

// buildQuery validates page/per_page/keyword/mid against the contract and
// returns the wire shape. It only emits the four whitelisted keys; a stray key
// can never be sent (the server 422s unknown keys elsewhere, but this page never
// invents them). keyword is trimmed and omitted when empty; mid is omitted when
// unset (null/''), so "no filter" and "mid=0 (module all)" stay distinct.
//
// Returns { ok: true, query: {page, per_page, ...}, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, keyword = '', mid = null } = {}) {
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

  const kw = typeof keyword === 'string' ? keyword.trim() : ''
  if (kw !== '') {
    if (runeCount(kw) > KEYWORD_MAX_LEN) {
      errors.push({ field: 'keyword', message: `keyword 不能超过 ${KEYWORD_MAX_LEN} 个字符` })
    } else {
      query.keyword = kw
    }
  }

  const m = toMid(mid)
  if (m === undefined) {
    errors.push({ field: 'mid', message: 'mid 必须是大于等于 0 的整数' })
  } else if (m !== null) {
    query.mid = m
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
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

// parseRefreshData parses the GVA refresh `data` payload — the v11
// {locked, batches, rows, aborted} shape. Booleans are coerced strictly (only
// === true counts); counts fall back to 0 when absent.
export function parseRefreshData(data) {
  if (!data || typeof data !== 'object') {
    return makeError('invalid_response', '响应格式不正确', 200)
  }
  return {
    ok: true,
    locked: asBool(data.locked),
    batches: asInt(data.batches),
    rows: asInt(data.rows),
    aborted: asBool(data.aborted)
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

// parseRefreshResponse parses the refresh-hot POST response through the same GVA
// envelope, returning either {ok:true, locked, batches, rows, aborted} or the
// normalized {ok:false, code, message, httpStatus}.
export function parseRefreshResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return parseRefreshData(envelope)
  }
  if (envelope.code === 0) {
    return parseRefreshData(envelope.data)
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
        mid: null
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

// ---- Display helpers -----------------------------------------------------------

// formatErrorTitle composes the alert title shown in the error state.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}

// formatRefreshMessage renders a human summary of a successful refresh-hot
// outcome ({locked, batches, rows, aborted}):
//   - aborted: the flush was interrupted after some rows were written;
//   - !locked: another process held the lock, so this refresh was a no-op;
//   - locked: the buffer was drained and N rows were written in M batches.
export function formatRefreshMessage(r) {
  if (!r) return '刷新完成'
  if (r.aborted) {
    return `刷新被中止：已写入 ${r.rows} 条（${r.batches} 批）`
  }
  if (!r.locked) {
    return '刷新未执行：热词刷新任务正被其它进程处理'
  }
  return `刷新完成：写入 ${r.rows} 条热词（${r.batches} 批）`
}
