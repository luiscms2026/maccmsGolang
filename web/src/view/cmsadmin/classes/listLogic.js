// CMS admin classes pagination list logic (D03 V10098, GET /admin/classes).
//
// Pure helpers mirroring the v11 contract for the extended-class dictionary
// list (app/admin/controller/Klass.php::index, app/common/validate/
// KlassListValidate.php, app/common/validate/Pagination.php, KlassService::
// list/format). No Vue, no DOM, no network — index.vue performs the HTTP call
// through the existing GVA request layer (api.js) and feeds the result into
// these helpers, so the load/empty/error/permission transitions are testable
// without a browser and without real data.
//
// Contract:
//   GET /admin/classes?mid=<0|1|2|3|8|9|11|12>&page=1&per_page=20
//   Success envelope (GVA, already unwrapped by @/utils/request):
//     { code: 0, data: { items: [ClassDict], pagination: {...} }, msg }
//   ClassDict = { id, name, mid, use_count }  (KlassService::format)
//   Error envelope: { code: 7, data: { error: "<machine>" }, msg }
//   HTTP statuses: 200 ok / 401 unauthorized / 403 forbidden /
//                  422 validation_failed (invalid mid/page/per_page)

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const PAGE_MAX = 1000000000
export const PER_PAGE_MIN = 1
export const PER_PAGE_MAX = 100

// Allowed el-pagination page sizes, a subset of the 1..100 per_page contract.
export const PAGE_SIZES = Object.freeze([10, 20, 50, 100])

// The whitelisted class row keys returned by v11 KlassService::format().
export const CLASS_KEYS = Object.freeze(['id', 'name', 'mid', 'use_count'])

// v11 KlassService::ALLOWED_MID / KlassListValidate mid enum: 0=通用 (the
// type taxonomy) plus the seven content module ids. mid=0 is a valid filter,
// unlike the TypeService::ALLOWED_MID tree filter which has no 0.
export const ALLOWED_MID = Object.freeze([0, 1, 2, 3, 8, 9, 11, 12])

// mac_get_mid_code() labels plus mid=0 = 通用 (shared dictionary).
export const MID_LABELS = Object.freeze({
  0: '通用',
  1: '影片',
  2: '文章',
  3: '专题',
  8: '演员',
  9: '角色',
  11: '网址',
  12: '漫画'
})

export const ERROR_KIND = Object.freeze({
  UNAUTHENTICATED: 'unauthenticated',
  FORBIDDEN: 'forbidden',
  VALIDATION: 'validation',
  NOT_FOUND: 'not_found',
  SERVER: 'server',
  NETWORK: 'network'
})

// midOptions drives the filter <el-select>. "全部" is the cleared state
// (value null), so the options carry the 8 valid dictionary mid values.
export function midOptions() {
  return ALLOWED_MID.map((m) => ({ value: m, label: `${MID_LABELS[m]} · ${m}` }))
}

// midLabel maps a raw mid to its display label, falling back to the number.
export function midLabel(mid) {
  return MID_LABELS[mid] || String(mid ?? '')
}

// isStrictUint mirrors the Go adapter's mid/page/per_page parsing (integer,
// non-negative where required) without silently coercing malformed values like
// "1.5"/"abc"/"1,2".
const isStrictUint = (value) => {
  if (typeof value === 'number') return Number.isInteger(value) && value >= 0
  if (typeof value !== 'string' || value === '') return false
  if (!/^\d+$/.test(value)) return false
  return value === '0' || value[0] !== '0'
}

// normalizeMid maps a raw filter value (number/string/null/undefined/empty) to
// the integer sent to the server, or null for "all". Returns { value, valid } —
// invalid values must not be sent; the caller surfaces a validation state
// instead of guessing.
export function normalizeMid(raw) {
  if (raw === null || raw === undefined || raw === '') {
    return { value: null, valid: true }
  }
  const n = typeof raw === 'number' ? raw : Number(raw)
  if (!Number.isInteger(n) || !ALLOWED_MID.includes(n)) {
    return { value: null, valid: false }
  }
  return { value: n, valid: true }
}

// buildQuery normalizes the page/filter state into the wire query and returns
// per-field contract violations. Callers must not issue the request when
// errors is non-empty (the server would answer 422 validation_failed).
//
//   input: { page, perPage, mid }
//   return: { params, errors }  params = { page, per_page, mid? }
export function buildQuery(input = {}) {
  const errors = []
  const params = {}
  const { page, perPage, mid } = input

  // page: strict uint >= 1 and <= PAGE_MAX, default 1.
  if (page === undefined || page === null || page === '') {
    params.page = DEFAULT_PAGE
  } else if (!isStrictUint(page) || Number(page) < 1 || Number(page) > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 之间的整数` })
  } else {
    params.page = Number(page)
  }

  // per_page: strict uint 1..100, default 20.
  if (perPage === undefined || perPage === null || perPage === '') {
    params.per_page = DEFAULT_PER_PAGE
  } else if (
    !isStrictUint(perPage) ||
    Number(perPage) < PER_PAGE_MIN ||
    Number(perPage) > PER_PAGE_MAX
  ) {
    errors.push({
      field: 'per_page',
      message: `per_page 必须是 1 到 ${PER_PAGE_MAX} 之间的整数`
    })
  } else {
    params.per_page = Number(perPage)
  }

  // mid: optional; absent/empty = no filter. When present it must be a strict
  // uint within the allowed set (0,1,2,3,8,9,11,12).
  if (mid !== undefined && mid !== null && mid !== '') {
    if (!isStrictUint(mid) || !ALLOWED_MID.includes(Number(mid))) {
      errors.push({ field: 'mid', message: 'mid 取值不在允许集合内' })
    } else {
      params.mid = Number(mid)
    }
  }

  return { params, errors }
}

const toStr = (v) => (v === null || v === undefined ? '' : String(v))

const toInt = (v, fallback) => {
  const n = Number(v)
  return Number.isFinite(n) && Number.isInteger(n) ? n : fallback
}

// normalizeClass coerces a raw server row into the v11 whitelisted shape and
// drops unknown keys, mirroring KlassService::format(). It does not fabricate
// fields — missing values fall back to safe empty defaults.
export function normalizeClass(row) {
  const r = row || {}
  return {
    id: toInt(r.id, 0),
    name: toStr(r.name),
    mid: toInt(r.mid, 0),
    use_count: toInt(r.use_count, 0)
  }
}

function emptyPagination() {
  return {
    page: DEFAULT_PAGE,
    per_page: DEFAULT_PER_PAGE,
    total: 0,
    total_pages: 0
  }
}

// normalizePagination aligns ApiResponse::paginated's pagination field,
// deriving total_pages (ceil(total/per_page)) when the server omits it.
export function normalizePagination(pagination) {
  const p = pagination && typeof pagination === 'object' ? pagination : {}
  const perPage = toInt(p.per_page, DEFAULT_PER_PAGE)
  const total = toInt(p.total, 0)
  const totalPages =
    p.total_pages !== undefined
      ? toInt(p.total_pages, perPage > 0 ? Math.ceil(total / perPage) : 0)
      : perPage > 0
        ? Math.ceil(total / perPage)
        : 0
  return {
    page: toInt(p.page, DEFAULT_PAGE),
    per_page: perPage,
    total,
    total_pages: totalPages
  }
}

function fail(kind, code, message) {
  return { ok: false, error: { kind, code, message } }
}

// machineCodeToKind maps the v11 machine code (kept in data.error by the Go
// cmsadmin adapter) to a UI error kind. Accepts both the Go-side "unauthorized"
// and the v11 "unauthenticated" spelling.
function machineCodeToKind(code) {
  switch (code) {
    case 'unauthorized':
    case 'unauthenticated':
      return ERROR_KIND.UNAUTHENTICATED
    case 'forbidden':
      return ERROR_KIND.FORBIDDEN
    case 'validation_failed':
      return ERROR_KIND.VALIDATION
    case 'not_found':
      return ERROR_KIND.NOT_FOUND
    default:
      return ERROR_KIND.SERVER
  }
}

// normalizePageEnvelope turns a GVA success envelope (already unwrapped by the
// shared request layer: code/data/msg) into { ok, items, pagination } or a
// failure into { ok: false, error: { kind, code, message } }. It only does
// shape validation — list fields pass through untouched, no fabricated data.
export function normalizePageEnvelope(envelope) {
  if (envelope && typeof envelope === 'object' && envelope.code === 0) {
    const data = envelope.data && typeof envelope.data === 'object' ? envelope.data : null
    if (!data || !Array.isArray(data.items) || !data.pagination || typeof data.pagination !== 'object') {
      return fail(ERROR_KIND.SERVER, '', '响应格式不符合契约')
    }
    return {
      ok: true,
      items: data.items.map(normalizeClass),
      pagination: normalizePagination(data.pagination)
    }
  }
  const code = (envelope && envelope.data && envelope.data.error) || ''
  const msg = (envelope && envelope.msg) || ''
  return fail(machineCodeToKind(code), code, msg)
}

// classifyHttpError maps an axios-like rejection to a normalized failure. A
// missing response means the request never reached the server (network).
export function classifyHttpError(err) {
  if (!err || !err.response) {
    return fail(ERROR_KIND.NETWORK, '', '网络请求失败，请检查网络后重试')
  }
  const status = err.response.status
  const data = err.response.data || {}
  const code = (data.data && data.data.error) || ''
  const msg = data.msg || ''
  if (status === 401) {
    return fail(ERROR_KIND.UNAUTHENTICATED, code || 'unauthorized', msg || '未登录或身份已失效')
  }
  if (status === 403) {
    return fail(ERROR_KIND.FORBIDDEN, code || 'forbidden', msg || '没有访问扩展分类列表的权限')
  }
  if (status === 422) {
    return fail(ERROR_KIND.VALIDATION, code || 'validation_failed', msg || '查询参数不合法')
  }
  if (status === 404) {
    return fail(ERROR_KIND.NOT_FOUND, code || 'not_found', msg || '资源不存在')
  }
  return fail(ERROR_KIND.SERVER, code || 'internal_error', msg || '服务器开小差了，请稍后重试')
}

// initialLoadState / reduceLoadState / viewState are a tiny pure state machine
// that the page drives, so the load/empty/error/permission transitions are
// asserted by tests without mounting the component.
export function initialLoadState() {
  return { loading: false, loaded: false, error: null, items: [], pagination: emptyPagination() }
}

export function reduceLoadState(state, event) {
  switch (event.type) {
    case 'start':
      return { ...state, loading: true, error: null }
    case 'success':
      return {
        loading: false,
        loaded: true,
        error: null,
        items: event.items || [],
        pagination: event.pagination || emptyPagination()
      }
    case 'failure':
      return {
        loading: false,
        loaded: true,
        error: event.error || fail(ERROR_KIND.SERVER, '', '加载失败').error,
        items: [],
        pagination: emptyPagination()
      }
    default:
      return state
  }
}

// viewState derives the render branch the page shows for a given load state.
export function viewState(state) {
  if (state.error) {
    if (state.error.kind === ERROR_KIND.FORBIDDEN) return 'forbidden'
    if (state.error.kind === ERROR_KIND.UNAUTHENTICATED) return 'unauthenticated'
    return 'error'
  }
  if (!state.loaded) return 'loading'
  if (state.items.length === 0) return 'empty'
  return 'ready'
}
