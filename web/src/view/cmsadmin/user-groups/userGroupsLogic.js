// D08 会员组分页列表（GET /admin/user-groups）纯逻辑。
//
// 本模块是 v11 后台接口的“前端镜像”：分页查询参数、分页响应形状、条目字段
// 白名单、错误分类与视图状态机。全部为纯函数（不碰 Vue、DOM、网络、存储），
// 由 userGroupsLogic.test.js 直接驱动，无需真实后端即可验证契约。
//
// 契约依据（只读 PHP 参考）：
//   - app/admin/controller/UserGroup.php:index —— GET /admin/user-groups，仅 page/per_page
//   - app/common/service/UserGroupService.php:list / :format —— items 形状与 id 升序
//   - app/common/util/ApiResponse.php:paginated —— items + pagination 信封
//   - app/common/validate/Pagination.php —— page ∈ [1, 1e9]，per_page ∈ [1, 100]
//   - app/admin/route/route.php:669 —— 权限 user_group.read
//   - docs/contracts/openapi.yaml admin-user-group —— UserGroup 字段白名单
//
// 响应信封说明：Go 后台（server/api/v1/cmsadmin/admins.go 先例）沿用 GVA 信封
// {code, data, msg}，其中 data 为 v11 的 {items, pagination}；错误时
// {code:7, data:{error:机器码}, msg}。unwrapData 同时容忍 v11 原生信封
// {status, data, trace_id}，便于整合人接线时切换。

// 分页边界（与 v11 Pagination 校验一致）。
export const PAGE_DEFAULT = 1
export const PAGE_MAX = 1000000000
export const PER_PAGE_DEFAULT = 20
export const PER_PAGE_MAX = 100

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

// 会员组条目字段白名单（v11 UserGroupService::format() 的返回键）。
export const USER_GROUP_FIELDS = Object.freeze([
  'id',
  'name',
  'status',
  'type_rules',
  'popedom',
  'points_exempt',
  'points_day',
  'points_week',
  'points_month',
  'points_year',
  'points_free',
  'activity_points',
  'activity_start_at',
  'activity_end_at',
  'created_at',
  'updated_at'
])

// type_rules 元素上限（对应 type.id 的 smallint unsigned 合法区间）。
export const MAX_TYPE_ID = 65535

const toInt = (v, fallback) => {
  const n = typeof v === 'number' ? v : Number(v)
  return Number.isInteger(n) ? n : fallback
}

const toStr = (v) => (typeof v === 'string' ? v : v == null ? '' : String(v))

const toBool = (v, fallback = false) => {
  if (typeof v === 'boolean') return v
  if (v === 1 || v === '1' || v === 'true') return true
  if (v === 0 || v === '0' || v === 'false' || v === '' || v == null) return false
  return fallback
}

const toObject = (v) => (v && typeof v === 'object' && !Array.isArray(v) ? v : {})

// normalizeInt 把值归一成 [min, max] 内整数；无法解析或越界一律回退 fallback。
// 注意这是前端防御性归一：分页组件只产出合法整数，真正越界的输入由服务端
// 422 validation_failed 兜底（v11 Pagination 校验），不在此重复报错。
function normalizeInt(value, fallback, min, max) {
  const n = toInt(value, NaN)
  if (!Number.isInteger(n) || n < min || n > max) return fallback
  return n
}

// buildUserGroupsQuery 把视图层 {page, perPage} 转成 v11 查询串契约
// {page, per_page}。非法/缺省回退默认值（page=1, per_page=20）。
export function buildUserGroupsQuery(page, perPage) {
  return {
    page: normalizeInt(page, PAGE_DEFAULT, 1, PAGE_MAX),
    per_page: normalizeInt(perPage, PER_PAGE_DEFAULT, 1, PER_PAGE_MAX)
  }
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

// normalizeTypeRules 归一 type_rules：保留通配 `*` 原样（不能被强转成 0，
// 同 UserGroupService::format() 处理），整数元素仅保留 1..65535。
export function normalizeTypeRules(v) {
  if (!Array.isArray(v)) return []
  const out = []
  for (const item of v) {
    if (item === '*') {
      out.push('*')
      continue
    }
    const n = toInt(item, NaN)
    if (Number.isInteger(n) && n >= 1 && n <= MAX_TYPE_ID) out.push(n)
  }
  return out
}

// normalizeUserGroupItem 白名单化单个条目，字段与类型对齐 v11 UserGroupService::format。
export function normalizeUserGroupItem(item) {
  const src = item && typeof item === 'object' ? item : {}
  return {
    id: toInt(src.id, 0),
    name: toStr(src.name),
    status: toInt(src.status, 0),
    type_rules: normalizeTypeRules(src.type_rules),
    popedom: toObject(src.popedom),
    points_exempt: toBool(src.points_exempt, false),
    points_day: toInt(src.points_day, 0),
    points_week: toInt(src.points_week, 0),
    points_month: toInt(src.points_month, 0),
    points_year: toInt(src.points_year, 0),
    points_free: toInt(src.points_free, 0),
    activity_points: toObject(src.activity_points),
    activity_start_at: toObject(src.activity_start_at),
    activity_end_at: toObject(src.activity_end_at),
    created_at: toStr(src.created_at),
    updated_at: toStr(src.updated_at)
  }
}

// normalizeUserGroups 把 v11 分页响应归一成 {items, page, perPage, total, totalPages}。
// items 缺失/非数组按空处理；pagination 各字段缺省回退默认或按 total 推算。
export function normalizeUserGroups(data) {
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
    items: rawItems.map(normalizeUserGroupItem),
    page: normalizeInt(pagination.page, PAGE_DEFAULT, 1, PAGE_MAX),
    perPage,
    total,
    totalPages
  }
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

// formatTypeRules 把归一后的 type_rules 转成可读文本：含通配 `*` 显示“全部”，
// 空数组显示“无”，否则用逗号连接整数元素。
export function formatTypeRules(typeRules) {
  const rules = Array.isArray(typeRules) ? typeRules : []
  if (rules.length === 0) return '无'
  if (rules.includes('*')) return '全部'
  return rules.join(', ')
}

// formatPointsPricing 把四个时长定价归一成可读摘要。
export function formatPointsPricing(item) {
  const src = item && typeof item === 'object' ? item : {}
  return `日${toInt(src.points_day, 0)} 周${toInt(src.points_week, 0)} 月${toInt(src.points_month, 0)} 年${toInt(src.points_year, 0)}`
}
