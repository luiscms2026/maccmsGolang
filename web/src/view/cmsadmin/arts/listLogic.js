// CMS admin arts list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of the `GET /admin/arts` list contract (V17645, domain
// 03-catalog.md A3 / reference/raw/routes.tsv:105):
//
//   - query whitelist + validation (page/per_page/order/repeat from
//     ArtListValidate; type_id/level/status/is_locked/has_points/pic/wd/
//     recycle/check from ArtListFilter::fromArray)
//   - response mapping ({items, pagination} inside the GVA code/data/msg
//     envelope — the admin adapter keeps the v11 item/pagination shape)
//   - UI state classification (loading/empty/error/permission)
//
// Everything is injectable — filter state and response data are plain
// objects — so the page can be driven and tested without touching the
// network or a real store. The server stays the authoritative validator.

// `order` values accepted by the contract (ArtListValidate: order rule).
export const ORDER_VALUES = Object.freeze([
  'updated_at',
  'id',
  'hits',
  'hits_day',
  'hits_week',
  'hits_month'
])
export const DEFAULT_ORDER = 'updated_at'

// `pic` filter enum (ArtListFilter: pic ∈ {empty, external, sync_failed}).
export const PIC_FILTERS = Object.freeze(['empty', 'external', 'sync_failed'])

// `per_page` bounds (ArtListValidate: between 1 and 100).
export const MIN_PER_PAGE = 1
export const MAX_PER_PAGE = 100
export const DEFAULT_PER_PAGE = 20

// `wd` max length in characters (ArtListFilter: stringOrNull(wd, 100)).
export const WD_MAX_LENGTH = 100

// `check_state` machine codes (ContentCheckAdminService STATE_*).
export const CHECK_STATE = Object.freeze({
  UNCHECKED: 0,
  OK: 1,
  FAILING: 2,
  DISABLED: 3,
  ADMIN_DISABLED: 4
})

// `seo_ai_status` (SeoAiStatusReader STATUS_*).
export const SEO_AI_STATUS = Object.freeze({
  NONE: 0,
  OPTIMIZED: 1,
  FALLBACK: 2
})

// Bounds for the integer filters (ArtListFilter::uintOrNull).
const FILTER_BOUNDS = Object.freeze({
  type_id: { min: 1, max: 4294967295 },
  level: { min: 0, max: 9 },
  status: { min: 0, max: 1 },
  is_locked: { min: 0, max: 1 },
  has_points: { min: 0, max: 1 },
  check: { min: 0, max: 4 }
})

const isIntegerNumber = (v) =>
  typeof v === 'number' && Number.isFinite(v) && Number.isInteger(v)

const isStrictUintString = (v) => {
  if (typeof v !== 'string' || v === '') return false
  return /^(0|[1-9][0-9]*)$/.test(v)
}

// hasDisallowedChar mirrors v11 FormatCharGuard::PATTERN for the single-line
// `wd` field: ASCII control chars + DEL, Unicode line/paragraph separators
// U+2028/U+2029, and Unicode Cf format chars (except ZWNJ U+200C, ZWJ
// U+200D and soft hyphen U+00AD which are explicitly allowed).
export function hasDisallowedChar(value) {
  if (typeof value !== 'string') return true
  // This security-guard regex intentionally matches the control/format
  // characters that v11 FormatCharGuard::PATTERN rejects. The two lint rules
  // below warn about such characters appearing in source code, so they are
  // scoped off for this single guard expression.
  /* eslint-disable no-control-regex, no-misleading-character-class */
  return /[\x00-\x1F\x7F\u2028\u2029]|(?![\u200C\u200D\u00AD])\p{Cf}/u.test(value)
  /* eslint-enable no-control-regex, no-misleading-character-class */
}

// normalizeBoolFlag mirrors ArtListFilter::boolFlag: 1/'1' → true,
// 0/'0' → false, anything else → null (invalid).
function normalizeBoolFlag(value) {
  if (value === 1 || value === '1' || value === true) return true
  if (value === 0 || value === '0' || value === false) return false
  return null
}

// toUintOrNull validates a single optional integer filter against its bounds.
// Returns the normalized non-negative integer, null when the field is absent/
// empty, or a string error message when invalid (mirrors 422 validation).
function toUintOrNull(raw, key) {
  if (raw === null || raw === undefined || raw === '') return { value: null }
  let n
  if (isIntegerNumber(raw)) {
    n = raw
  } else if (isStrictUintString(raw)) {
    n = Number(raw)
  } else {
    return { error: `${key} 必须是整数` }
  }
  const bounds = FILTER_BOUNDS[key]
  if (n < bounds.min || n > bounds.max) {
    return { error: `${key} 必须在 ${bounds.min} 到 ${bounds.max} 之间` }
  }
  return { value: n }
}

// buildQuery validates a filter/form state and produces the contract query
// params for `GET /admin/arts`. It always emits page/per_page/order; it emits
// repeat/recycle as '1' only when truthy (default '0'); it omits every empty
// filter so the server-side default applies. Returns { params, errors } where
// errors is an array of { field, message } — non-empty errors means the query
// must not be sent (mirrors the 422 contract behaviour client-side).
export function buildQuery(input = {}) {
  const errors = []

  const pageRaw = input.page ?? 1
  const page = isIntegerNumber(pageRaw) && pageRaw >= 1 ? pageRaw : null
  if (page === null) {
    errors.push({ field: 'page', message: 'page 必须是 ≥1 的整数' })
  }

  const perRaw = input.perPage ?? DEFAULT_PER_PAGE
  const perPage =
    isIntegerNumber(perRaw) && perRaw >= MIN_PER_PAGE && perRaw <= MAX_PER_PAGE
      ? perRaw
      : null
  if (perPage === null) {
    errors.push({
      field: 'per_page',
      message: `per_page 必须在 ${MIN_PER_PAGE} 到 ${MAX_PER_PAGE} 之间`
    })
  }

  const orderRaw = input.order ?? DEFAULT_ORDER
  const order = ORDER_VALUES.includes(orderRaw) ? orderRaw : null
  if (order === null) {
    errors.push({ field: 'order', message: 'order 取值不合法' })
  }

  const repeatFlag = normalizeBoolFlag(input.repeat ?? false)
  if (repeatFlag === null) {
    errors.push({ field: 'repeat', message: 'repeat 只能是 0 或 1' })
  }

  const recycleFlag = normalizeBoolFlag(input.recycle ?? false)
  if (recycleFlag === null) {
    errors.push({ field: 'recycle', message: 'recycle 只能是 0 或 1' })
  }

  const params = {}
  if (page !== null) params.page = page
  if (perPage !== null) params.per_page = perPage
  if (order !== null) params.order = order
  if (repeatFlag === true) params.repeat = '1'
  if (recycleFlag === true) params.recycle = '1'

  // Optional integer filters (type_id/level/status/is_locked/has_points/check).
  const intFilters = [
    ['type_id', input.typeId],
    ['level', input.level],
    ['status', input.status],
    ['is_locked', input.isLocked],
    ['has_points', input.hasPoints],
    ['check', input.check]
  ]
  for (const [key, raw] of intFilters) {
    const { value, error } = toUintOrNull(raw, key)
    if (error) {
      errors.push({ field: key, message: error })
    } else if (value !== null) {
      params[key] = value
    }
  }

  // pic enum filter.
  if (input.pic !== null && input.pic !== undefined && input.pic !== '') {
    if (PIC_FILTERS.includes(input.pic)) {
      params.pic = input.pic
    } else {
      errors.push({ field: 'pic', message: 'pic 取值不合法' })
    }
  }

  // wd keyword filter: trimmed, ≤100 chars, no disallowed control/format chars.
  if (input.wd !== null && input.wd !== undefined && input.wd !== '') {
    if (typeof input.wd !== 'string') {
      errors.push({ field: 'wd', message: 'wd 必须是字符串' })
    } else {
      const wd = input.wd.trim()
      if (wd === '') {
        // empty keyword is treated as absent (matches server stringOrNull trim)
      } else if (wd.length > WD_MAX_LENGTH) {
        errors.push({ field: 'wd', message: `wd 不能超过 ${WD_MAX_LENGTH} 个字符` })
      } else if (hasDisallowedChar(wd)) {
        errors.push({ field: 'wd', message: 'wd 含不允许的字符' })
      } else {
        params.wd = wd
      }
    }
  }

  return { params, errors }
}

// normalizePage maps the GVA data payload ({items, pagination}) to a stable
// {items, total, page, perPage, totalPages} shape. Missing/invalid payloads
// degrade to an empty page rather than throwing, so a malformed server reply
// still renders the empty state instead of a broken page.
export function normalizePage(data) {
  const rawItems = Array.isArray(data?.items) ? data.items : []
  const pagination = data?.pagination ?? {}
  const page = Number.isFinite(pagination.page) ? pagination.page : 1
  const perPage = Number.isFinite(pagination.per_page)
    ? pagination.per_page
    : DEFAULT_PER_PAGE
  const total = Number.isFinite(pagination.total) ? pagination.total : rawItems.length
  const totalPages =
    Number.isFinite(pagination.total_pages) && pagination.total_pages >= 0
      ? pagination.total_pages
      : perPage > 0
        ? Math.ceil(total / perPage)
        : 0
  return { items: rawItems, total, page, perPage, totalPages }
}

// classifyError maps an axios-style rejection to a UI classification. It only
// inspects the shape {response:{status, data}}, never reads real credentials.
// Returns { kind, message, status } where kind is one of:
//   'auth'       — 401 (identity invalid/expired)
//   'permission' — 403 or v11 machine code 'forbidden' (no art.read)
//   'validation' — 422 (query rejected, machine code in data.error)
//   'error'      — anything else (network/500/unknown)
export function classifyError(error) {
  const status = error?.response?.status
  const body = error?.response?.data
  const machine = body?.data?.error ?? body?.error
  const message = body?.msg || error?.message || '请求失败'

  if (status === 401) {
    return { kind: 'auth', message: '未登录或登录已失效', status }
  }
  if (status === 403 || machine === 'forbidden') {
    return { kind: 'permission', message: '没有文章列表的访问权限', status }
  }
  if (status === 422 || machine === 'validation_failed') {
    return { kind: 'validation', message: message || '查询参数不合法', status }
  }
  return { kind: 'error', message, status }
}

// classifyState decides the page state from the load outcome. States:
// loading → permission → error → empty → ready. items===null means "not yet
// loaded successfully" (an empty array is a real empty result).
export function classifyState({ loading = false, errorKind = null, items = null } = {}) {
  if (loading) return 'loading'
  if (errorKind === 'permission') return 'permission'
  if (errorKind === 'auth') return 'auth'
  if (errorKind !== null) return 'error'
  if (!Array.isArray(items)) return 'loading'
  return items.length === 0 ? 'empty' : 'ready'
}

// hasItems is a tiny helper the page uses to decide whether to render the
// table + pagination or an empty-state placeholder.
export function hasItems(page) {
  return Array.isArray(page?.items) && page.items.length > 0
}
