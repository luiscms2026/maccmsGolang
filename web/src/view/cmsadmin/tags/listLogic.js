// CMS admin tags pagination list logic (D03 V09872, GET /admin/tags).
//
// Pure helpers mirroring the v11 contract:
//   - app/common/validate/Pagination.php        page 1..1e9, per_page 1..100
//   - app/common/service/TagService.php::format()  id/name/slug/use_count
//   - app/common/util/ApiResponse.php::paginated() items + pagination
//
// No Vue, no DOM, no network. index.vue performs the HTTP call through the
// existing GVA request layer and feeds the result into parseListResponse /
// classifyError; the load/empty/error/forbidden transitions are derived by
// deriveState so the whole interaction is testable without a browser.

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const PAGE_MAX = 1000000000
export const PER_PAGE_MIN = 1
export const PER_PAGE_MAX = 100

// Allowed el-pagination page sizes, a subset of the 1..100 per_page contract.
export const PAGE_SIZES = Object.freeze([10, 20, 50, 100])

// The whitelisted tag row keys returned by v11 TagService::format().
export const TAG_KEYS = Object.freeze(['id', 'name', 'slug', 'use_count'])

export const LIST_STATE = Object.freeze({
  LOADING: 'loading',
  READY: 'ready',
  EMPTY: 'empty',
  ERROR: 'error',
  FORBIDDEN: 'forbidden'
})

export const ERROR_KIND = Object.freeze({
  FORBIDDEN: 'forbidden',
  UNAUTHENTICATED: 'unauthenticated',
  VALIDATION: 'validation',
  SERVER: 'server',
  NETWORK: 'network',
  UNKNOWN: 'unknown'
})

const isIntegerLike = (v) => {
  if (typeof v === 'number') return Number.isInteger(v)
  return /^-?\d+$/.test(String(v ?? ''))
}

const toInt = (v, fallback) => {
  const n = Number(v)
  return Number.isFinite(n) && Number.isInteger(n) ? n : fallback
}

// normalizePageParams applies the v11 pagination defaults and boundaries.
// Returns { page, perPage, errors }; errors is empty when both are valid.
export function normalizePageParams(input = {}) {
  const raw = input || {}
  const pageRaw =
    raw.page === undefined || raw.page === null || raw.page === ''
      ? DEFAULT_PAGE
      : raw.page
  const perPageRaw =
    raw.per_page === undefined || raw.per_page === null || raw.per_page === ''
      ? DEFAULT_PER_PAGE
      : raw.per_page

  const errors = []
  let page = pageRaw
  let perPage = perPageRaw

  if (!isIntegerLike(pageRaw)) {
    errors.push('page 必须是整数')
  } else {
    page = Number(pageRaw)
    if (page < 1) errors.push('page 不能小于 1')
    else if (page > PAGE_MAX) errors.push(`page 不能大于 ${PAGE_MAX}`)
  }

  if (!isIntegerLike(perPageRaw)) {
    errors.push('per_page 必须是整数')
  } else {
    perPage = Number(perPageRaw)
    if (perPage < PER_PAGE_MIN || perPage > PER_PAGE_MAX) {
      errors.push(`per_page 必须在 ${PER_PAGE_MIN} 到 ${PER_PAGE_MAX} 之间`)
    }
  }

  return { page, perPage, errors }
}

// buildQuery normalizes params and emits the wire query ({ page, per_page })
// plus any contract violations. The caller must not send the request when
// errors is non-empty (the server would answer 422 validation_failed).
export function buildQuery(input = {}) {
  const { page, perPage, errors } = normalizePageParams(input)
  return { query: { page, per_page: perPage }, errors }
}

// totalPages mirrors ApiResponse::paginated(): ceil(total / perPage), 0 when
// perPage <= 0.
export function totalPages(total, perPage) {
  const t = Number(total) || 0
  const p = Number(perPage)
  return p > 0 ? Math.ceil(t / p) : 0
}

// normalizeTag coerces a raw row into the v11 whitelisted shape and drops any
// unknown keys, mirroring TagService::format().
export function normalizeTag(row) {
  const r = row || {}
  return {
    id: toInt(r.id, 0),
    name: String(r.name ?? ''),
    slug: String(r.slug ?? ''),
    use_count: toInt(r.use_count, 0)
  }
}

// unwrapBody returns the response body whether the caller hands over the raw
// body or the axios response wrapper ({ data, headers, config, ... }). The GVA
// request layer resolves the body for `code` envelopes but returns the full
// axios response for bodies without `code` (the v11 `status` envelope), so the
// adapter has to be able to unwrap both.
export function unwrapBody(resp) {
  if (!resp || typeof resp !== 'object') return resp
  if (
    'data' in resp &&
    (resp.headers !== undefined || resp.config !== undefined)
  ) {
    return resp.data
  }
  return resp
}

function emptyPagination() {
  return {
    page: DEFAULT_PAGE,
    per_page: DEFAULT_PER_PAGE,
    total: 0,
    total_pages: 0
  }
}

function errorResult(code, message, kind = ERROR_KIND.SERVER) {
  return {
    ok: false,
    items: [],
    pagination: emptyPagination(),
    error: { kind, code, message }
  }
}

function successBody(data) {
  const d = data && typeof data === 'object' ? data : {}
  const items = Array.isArray(d.items) ? d.items.map(normalizeTag) : []
  const p = d.pagination && typeof d.pagination === 'object' ? d.pagination : {}
  const page = toInt(p.page, DEFAULT_PAGE)
  const perPage = toInt(p.per_page, DEFAULT_PER_PAGE)
  const total = toInt(p.total, 0)
  const totalPagesValue =
    p.total_pages !== undefined
      ? toInt(p.total_pages, totalPages(total, perPage))
      : totalPages(total, perPage)
  return {
    ok: true,
    items,
    pagination: {
      page,
      per_page: perPage,
      total,
      total_pages: totalPagesValue
    },
    error: null
  }
}

// parseListResponse normalizes a GET /admin/tags success or failure body into
// { ok, items, pagination, error }. It accepts both envelopes the existing
// request layer can hand back: the GVA { code, data, msg } envelope (code===0
// success) and the v11 { status, data, trace_id } envelope (status==='ok').
export function parseListResponse(resp) {
  const body = unwrapBody(resp)
  const obj = body && typeof body === 'object' ? body : {}

  if (typeof obj.code === 'number') {
    if (obj.code !== 0) {
      const code =
        obj.data && typeof obj.data === 'object' && obj.data.error
          ? String(obj.data.error)
          : 'internal_error'
      return errorResult(code, obj.msg || '请求失败')
    }
    return successBody(obj.data)
  }

  if (obj.status === 'ok') return successBody(obj.data)

  const code = obj.error ? String(obj.error) : 'invalid_response'
  const message = obj.message || '响应格式错误'
  return errorResult(code, message)
}

// classifyError maps an axios rejection (or a { status, data } shape) into a
// classified error for the UI. 401/403/422 are the V09872 negative cases;
// everything else falls back to server/network/unknown.
export function classifyError(error) {
  const resp = error && error.response
  const httpStatus = resp && typeof resp.status === 'number' ? resp.status : 0
  const body = resp && resp.data ? resp.data : null

  let code = ''
  let message = ''
  if (body && typeof body === 'object') {
    if (typeof body.error === 'string' && body.error) code = body.error
    else if (
      body.data &&
      typeof body.data === 'object' &&
      typeof body.data.error === 'string'
    ) {
      code = body.data.error
    }
    message = String(body.message || body.msg || '')
  }

  if (httpStatus === 401) {
    return {
      kind: ERROR_KIND.UNAUTHENTICATED,
      code: code || 'unauthenticated',
      message: message || '未登录或登录已过期'
    }
  }
  if (httpStatus === 403) {
    return {
      kind: ERROR_KIND.FORBIDDEN,
      code: code || 'forbidden',
      message: message || '没有访问权限'
    }
  }
  if (httpStatus === 422) {
    return {
      kind: ERROR_KIND.VALIDATION,
      code: code || 'validation_failed',
      message: message || '参数校验失败'
    }
  }
  if (httpStatus >= 500) {
    return {
      kind: ERROR_KIND.SERVER,
      code: code || 'internal_error',
      message: message || '服务器内部错误'
    }
  }
  if (httpStatus === 0) {
    return {
      kind: ERROR_KIND.NETWORK,
      code: 'network_error',
      message: (error && error.message) || '网络连接失败'
    }
  }
  return {
    kind: ERROR_KIND.UNKNOWN,
    code: code || 'unknown_error',
    message: message || '请求失败'
  }
}

// deriveState computes the list view state from the raw load outcome. The
// forbidden branch maps only the 403 permission denial; every other failure
// (network/500/422/unauthenticated) collapses to the generic error state.
export function deriveState(loading, items, error) {
  if (loading) return LIST_STATE.LOADING
  if (error) {
    return error.kind === ERROR_KIND.FORBIDDEN
      ? LIST_STATE.FORBIDDEN
      : LIST_STATE.ERROR
  }
  if (!items || items.length === 0) return LIST_STATE.EMPTY
  return LIST_STATE.READY
}
