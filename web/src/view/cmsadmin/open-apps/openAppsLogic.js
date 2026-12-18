// D17 开放应用凭据分页列表（GET /admin/open-apps）纯逻辑。
//
// 本模块是 v11 后台接口的“前端镜像”：分页 + status 过滤查询参数、分页响应
// 形状、条目字段白名单、错误分类与视图状态机。全部为纯函数（不碰 Vue、DOM、
// 网络、存储），由 openAppsLogic.test.js 直接驱动，无需真实后端即可验证契约。
//
// 契约依据（只读 PHP 参考 + 现有 Go 适配器）：
//   - app/admin/controller/OpenApp.php:index —— GET /admin/open-apps，page/per_page
//   - app/common/service/openapi/OpenAppService.php:list —— 白名单键 page/per_page/status、
//     status 经 assertStatus 严格校验、按 id 降序
//   - app/common/service/openapi/OpenAppService.php:format —— items 形状，app_secret 恒掩码
//   - app/common/util/ApiResponse.php:paginated —— items + pagination 信封
//   - app/common/validate/Pagination.php —— page ∈ [1, 1e9]，per_page ∈ [1, 100]
//   - server/api/v1/openapp/openapp.go —— Go 侧 List 用 GVA 信封 {code,data,msg}，
//     data 为 v11 的 {items, pagination}；错误 {code:7, data:{error:机器码}, msg}
//   - server/service/openapp/credentials/credentials.go —— status 0/1、SecretMask、
//     scope 白名单 content:read / content:ingest
//
// 权限点：open_app.read（app/admin/route/route.php:1424）；页面只渲染权限态，
// 鉴权在服务端。

// 分页边界（与 v11 Pagination 校验一致）。
export const PAGE_DEFAULT = 1
export const PAGE_MAX = 1000000000
export const PER_PAGE_DEFAULT = 20
export const PER_PAGE_MAX = 100

// open_app.status（v11 OpenAppService::STATUS_*）。
export const STATUS_DISABLED = 0
export const STATUS_ENABLED = 1

// app_secret 读取接口的固定掩码（v11 SecretMask::MASK / credentials.SecretMask）。
export const SECRET_MASK = '********'

// scope 白名单（v11 OpenAppScope::ALL）。
export const SCOPE_CONTENT_READ = 'content:read'
export const SCOPE_CONTENT_INGEST = 'content:ingest'

// scope 显示名（纯展示，不参与契约）。
export const SCOPE_LABELS = Object.freeze({
  [SCOPE_CONTENT_READ]: '内容读取',
  [SCOPE_CONTENT_INGEST]: '内容接收'
})

// 视图状态：加载中 / 无权限 / 出错 / 空 / 就绪。
export const VIEW_STATE = Object.freeze({
  LOADING: 'loading',
  PERMISSION: 'permission',
  ERROR: 'error',
  EMPTY: 'empty',
  READY: 'ready'
})

// 错误类别（classifyError 的返回值 kind）。
export const ERROR_KIND = Object.freeze({
  FORBIDDEN: 'forbidden',
  UNAUTHORIZED: 'unauthorized',
  VALIDATION: 'validation',
  NETWORK: 'network',
  SERVER: 'server',
  UNKNOWN: 'unknown'
})

// open_app 条目字段白名单（v11 OpenAppService::format() 的返回键）。
export const OPEN_APP_FIELDS = Object.freeze([
  'id',
  'name',
  'app_key',
  'app_secret',
  'status',
  'scope',
  'daily_quota',
  'remark',
  'last_called_at',
  'created_at',
  'updated_at'
])

const toInt = (v, fallback) => {
  const n = typeof v === 'number' ? v : Number(v)
  return Number.isInteger(n) ? n : fallback
}

const toStr = (v) => (typeof v === 'string' ? v : v == null ? '' : String(v))

// normalizeInt 把值归一成 [min, max] 内整数；无法解析或越界一律回退 fallback。
// 前端防御性归一：分页组件只产出合法整数，真正越界的输入由服务端 422
// validation_failed 兜底（v11 Pagination 校验），不在此重复报错。
function normalizeInt(value, fallback, min, max) {
  const n = toInt(value, NaN)
  if (!Number.isInteger(n) || n < min || n > max) return fallback
  return n
}

// toStatusNumber 把 status 过滤值归一成 0/1（number 或 digit-only 字符串），
// 其它值（null/''/越界/非数字）返回 null，表示“不过滤”——与 v11
// OpenAppService::list 的“status 为空/缺省不过滤”一致。
export function toStatusNumber(v) {
  if (v === STATUS_DISABLED || v === STATUS_ENABLED) return v
  if (v === '0') return STATUS_DISABLED
  if (v === '1') return STATUS_ENABLED
  return null
}

// buildOpenAppsQuery 把视图层 {page, perPage, status} 转成 v11 查询串契约
// {page, per_page, status?}。page/per_page 非法或越界回退默认；status 仅在
// 为合法 0/1 时携带，否则省略（v11 ALLOWED_LIST_KEYS = page/per_page/status）。
export function buildOpenAppsQuery(page, perPage, status) {
  const query = {
    page: normalizeInt(page, PAGE_DEFAULT, 1, PAGE_MAX),
    per_page: normalizeInt(perPage, PER_PAGE_DEFAULT, 1, PER_PAGE_MAX)
  }
  const s = toStatusNumber(status)
  if (s !== null) query.status = s
  return query
}

// unwrapData 从请求层返回值中取出 v11 的 {items, pagination}。
// 兼容三种形状：
//   - GVA 信封 {code, data, msg} → data
//   - v11 信封 {status, data, trace_id} → data
//   - 已解包 {items, pagination} → 原样
export function unwrapData(res) {
  if (res == null || typeof res !== 'object') return {}
  if (res.data !== undefined && (res.code !== undefined || res.trace_id !== undefined)) {
    return res.data ?? {}
  }
  return res
}

// normalizeScope 把 scope 归一成字符串数组，剔除非法成员（v11 json_decode 后
// 是 array<int,string>；Go 侧 toView 把 nil 归一成 []）。
export function normalizeScope(scope) {
  if (!Array.isArray(scope)) return []
  return scope.filter((s) => typeof s === 'string')
}

// normalizeOpenAppItem 白名单化单个条目，字段与类型对齐 v11
// OpenAppService::format() 与 Go openAppView。app_secret 恒为掩码占位串，
// 页面绝不显示明文（明文只出现在 create/resetSecret 的一次性响应，本页不涉及）。
export function normalizeOpenAppItem(item) {
  const src = item && typeof item === 'object' ? item : {}
  const lastCalledAt = src.last_called_at == null ? null : toStr(src.last_called_at)
  return {
    id: toInt(src.id, 0),
    name: toStr(src.name),
    app_key: toStr(src.app_key),
    app_secret: toStr(src.app_secret),
    status: toInt(src.status, STATUS_DISABLED),
    scope: normalizeScope(src.scope),
    daily_quota: toInt(src.daily_quota, 0),
    remark: toStr(src.remark),
    last_called_at: lastCalledAt,
    created_at: toStr(src.created_at),
    updated_at: toStr(src.updated_at)
  }
}

// normalizeOpenApps 把 v11 分页响应归一成 {items, page, perPage, total, totalPages}。
// items 缺失/非数组按空处理；pagination 各字段缺省回退默认或按 total 推算。
export function normalizeOpenApps(data) {
  const src = data && typeof data === 'object' ? data : {}
  const rawItems = Array.isArray(src.items) ? src.items : []
  const pagination = src.pagination && typeof src.pagination === 'object' ? src.pagination : {}

  const perPage = normalizeInt(pagination.per_page, PER_PAGE_DEFAULT, 1, PER_PAGE_MAX)
  const total = normalizeInt(pagination.total, 0, 0, Number.MAX_SAFE_INTEGER)
  const totalPages = normalizeInt(
    pagination.total_pages,
    perPage > 0 ? Math.ceil(total / perPage) : 0,
    0,
    Number.MAX_SAFE_INTEGER
  )

  return {
    items: rawItems.map(normalizeOpenAppItem),
    page: normalizeInt(pagination.page, PAGE_DEFAULT, 1, PAGE_MAX),
    perPage,
    total,
    totalPages
  }
}

// statusLabel / statusTagType 把 status 映射成展示文案与 el-tag type；越界值
// 给中性“未知”（后端只发 0/1）。
export function statusLabel(status) {
  const s = toStatusNumber(status)
  if (s === STATUS_ENABLED) return '启用'
  if (s === STATUS_DISABLED) return '禁用'
  return '未知'
}

export function statusTagType(status) {
  const s = toStatusNumber(status)
  if (s === STATUS_ENABLED) return 'success'
  if (s === STATUS_DISABLED) return 'info'
  return 'info'
}

// scopeLabel 把 scope 值映射成显示名，未知值原样返回（不伪造翻译）。
export function scopeLabel(scope) {
  return SCOPE_LABELS[scope] ?? scope
}

// classifyError 把 axios 风格的错误对象归一成 {kind, code, message}。
// kind ∈ ERROR_KIND；code 取机器码（GVA data.error 或 v11 error），缺失按
// HTTP 状态给默认码。用于区分 403 无权限、401 未登录、422 校验失败、
// 网络错误与 5xx 服务端错误。
export function classifyError(err) {
  const response = err && typeof err === 'object' ? err.response : null
  const status = toInt(response?.status, toInt(err?.status, 0))
  const body = response && typeof response.data === 'object' ? response.data : {}
  const machineCode = toStr(body?.data?.error) || toStr(body?.error)

  const message =
    (body && toStr(body.msg)) ||
    toStr(body?.message) ||
    toStr(err?.message) ||
    '请求失败'

  if (status === 0) {
    return { kind: ERROR_KIND.NETWORK, code: machineCode || 'network_error', message }
  }
  if (status === 401) {
    return { kind: ERROR_KIND.UNAUTHORIZED, code: machineCode || 'unauthorized', message }
  }
  if (status === 403) {
    return { kind: ERROR_KIND.FORBIDDEN, code: machineCode || 'forbidden', message }
  }
  if (status === 422) {
    return { kind: ERROR_KIND.VALIDATION, code: machineCode || 'validation_failed', message }
  }
  if (status >= 500) {
    return { kind: ERROR_KIND.SERVER, code: machineCode || 'internal_error', message }
  }
  return { kind: ERROR_KIND.UNKNOWN, code: machineCode || 'unknown', message }
}

// deriveViewState 由加载/结果标志推导视图状态。
//   - loading=true  → LOADING
//   - !ok 且 forbidden/unauthorized → PERMISSION（403/401 无访问权限）
//   - !ok 其它 → ERROR
//   - ok 且 items 为空 → EMPTY
//   - ok 且有 items → READY
export function deriveViewState({ loading, ok, kind, items }) {
  if (loading) return VIEW_STATE.LOADING
  if (!ok) {
    if (kind === ERROR_KIND.FORBIDDEN || kind === ERROR_KIND.UNAUTHORIZED) {
      return VIEW_STATE.PERMISSION
    }
    return VIEW_STATE.ERROR
  }
  return Array.isArray(items) && items.length > 0 ? VIEW_STATE.READY : VIEW_STATE.EMPTY
}
