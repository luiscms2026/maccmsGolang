// CMS admin plugin list logic (pure, no requests, no Vue, no DOM).
//
// This module is the frontend mirror of the v11 `GET /admin/plugins` contract:
//
//   app/admin/controller/Plugin.php::index  — query validation
//   app/common/service/plugin/PluginListService.php::list — filter/paging
//
// The endpoint is the plugin registry list (including slugs that are
// registered in code but never installed, status=0). Query params are
// `search`/`offset`/`limit`/`legacy_meta`; the response payload is
// `{ items, total, legacy_catalog }`. Everything here is injectable plain
// data, so the view state, query building and response parsing can be tested
// without touching the network or a store.

// Plugin lifecycle status, mirroring v11 PluginManager::STATUS_*.
export const PLUGIN_STATUS = Object.freeze({
  NOT_INSTALLED: 0,
  INSTALLED: 1,
  ENABLED: 2
})

// Display metadata per status. tagType maps to Element Plus el-tag `type`.
export const STATUS_META = Object.freeze({
  [PLUGIN_STATUS.NOT_INSTALLED]: { label: '未安装', tagType: 'info' },
  [PLUGIN_STATUS.INSTALLED]: { label: '已安装', tagType: 'warning' },
  [PLUGIN_STATUS.ENABLED]: { label: '已启用', tagType: 'success' }
})

// Contract bounds (v11 Plugin::index / PluginListService).
export const MAX_SEARCH_CODE_POINTS = 100
export const OFFSET_MIN = 0
export const OFFSET_MAX = 100000
export const LIMIT_MIN = 0
export const LIMIT_MAX = 100

// The UI view can be in exactly one of these states.
export const VIEW_STATE = Object.freeze({
  LOADING: 'loading',
  READY: 'ready',
  EMPTY: 'empty',
  FORBIDDEN: 'forbidden',
  UNAUTHORIZED: 'unauthorized',
  ERROR: 'error'
})

// codePointLength mirrors PHP mb_strlen: it counts Unicode code points, not
// UTF-16 code units, so astral characters (emoji etc.) count as one.
export function codePointLength(value) {
  return Array.from(String(value ?? '')).length
}

// statusLabel / statusTagType map a plugin status to its display metadata,
// falling back to a neutral "未知" entry for out-of-range values (the backend
// only emits 0/1/2).
export function statusLabel(status) {
  return STATUS_META[status]?.label ?? `未知(${status})`
}

export function statusTagType(status) {
  return STATUS_META[status]?.tagType ?? 'info'
}

// validateSearch mirrors the v11 length check: search must be a string of at
// most 100 code points. Returns null when valid, otherwise a message.
export function validateSearch(search) {
  if (search == null) return null
  if (typeof search !== 'string') return '搜索关键词必须是字符串'
  if (codePointLength(search) > MAX_SEARCH_CODE_POINTS) {
    return `搜索关键词不能超过 ${MAX_SEARCH_CODE_POINTS} 个字符`
  }
  return null
}

// validateOffset / validateLimit mirror Plugin::intParam bounds.
export function validateOffset(offset) {
  if (!Number.isInteger(offset)) return 'offset 必须是整数'
  if (offset < OFFSET_MIN || offset > OFFSET_MAX) {
    return `offset 必须在 ${OFFSET_MIN}–${OFFSET_MAX} 之间`
  }
  return null
}

export function validateLimit(limit) {
  if (!Number.isInteger(limit)) return 'limit 必须是整数'
  if (limit < LIMIT_MIN || limit > LIMIT_MAX) {
    return `limit 必须在 ${LIMIT_MIN}–${LIMIT_MAX} 之间`
  }
  return null
}

// buildQuery derives the GET query params from the UI paging model
// (1-based page + pageSize) per the v11 offset/limit contract:
//   offset = (page - 1) * pageSize, limit = pageSize.
// `search` is included only when non-empty; `legacy_meta=1` is included only
// when legacyMeta is truthy (the v10 legacy-catalog merge is off by default).
//
// Returns { params, errors } where errors is an array of { field, message }.
// When errors is non-empty the caller must not issue the request.
export function buildQuery({ search = '', page = 1, pageSize = 10, legacyMeta = false } = {}) {
  const errors = []

  const sErr = validateSearch(search)
  if (sErr) errors.push({ field: 'search', message: sErr })

  const pageNum = Number(page)
  const sizeNum = Number(pageSize)
  if (!Number.isInteger(pageNum) || pageNum < 1) {
    errors.push({ field: 'page', message: 'page 必须是 ≥1 的整数' })
  }
  if (!Number.isInteger(sizeNum) || sizeNum < 1 || sizeNum > LIMIT_MAX) {
    errors.push({ field: 'pageSize', message: `pageSize 必须在 1–${LIMIT_MAX} 之间` })
  }

  const offset = (pageNum - 1) * sizeNum
  const oErr = validateOffset(offset)
  if (oErr) errors.push({ field: 'offset', message: oErr })

  // Never emit a partial/broken query: any validation error yields no params.
  if (errors.length) return { params: {}, errors }

  const params = { offset, limit: sizeNum }
  if (search) params.search = search
  if (legacyMeta) params.legacy_meta = 1
  return { params, errors }
}

// normalizeListResponse parses the contract payload `{ items, total,
// legacy_catalog }` into the view model. It is defensive about the envelope
// but never fabricates rows: a payload that is not the contract shape yields
// an empty list (the caller surfaces an error/empty state), and `total` falls
// back to the length of the received items only when absent.
export function normalizeListResponse(data) {
  if (!data || typeof data !== 'object' || !Array.isArray(data.items)) {
    return { items: [], total: 0, legacyCatalog: false }
  }
  return {
    items: data.items,
    total: Number.isInteger(data.total) ? data.total : data.items.length,
    legacyCatalog: data.legacy_catalog === true
  }
}

// formatTimestamp renders an ISO/RFC3339 timestamp (or null) as a stable
// `YYYY-MM-DD HH:mm` local label; null/empty/unparseable → '-'. Display only,
// not part of the contract.
export function formatTimestamp(value) {
  if (value == null || value === '') return '-'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  const pad = (n) => String(n).padStart(2, '0')
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ` +
    `${pad(d.getHours())}:${pad(d.getMinutes())}`
  )
}

// classifyError maps an axios-style rejection to the view state. 401/403 are
// recognized distinctly (the global request layer already redirects on 401);
// everything else (422, 5xx, network failure, malformed response) is a generic
// error state.
export function classifyError(error) {
  const status = error?.response?.status
  if (status === 401) return VIEW_STATE.UNAUTHORIZED
  if (status === 403) return VIEW_STATE.FORBIDDEN
  return VIEW_STATE.ERROR
}
