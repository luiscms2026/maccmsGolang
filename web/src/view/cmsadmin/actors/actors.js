// 演员分页列表（GET /admin/actors）的本地请求适配与交互逻辑。
//
// 纯逻辑，不依赖 Vue、DOM 或共享请求层，便于在 `node --test` 中直接验证
// 查询分页契约、信封解析与失败分支。真实请求由 `index.vue` 注入共享请求层
// （`@/utils/request`）发起，本模块只负责：
//   1. buildQuery   —— 把页面状态归一化为契约查询参数（page/per_page + 筛选键），
//                      非法输入一律映射为 422 `validation_failed`（负例）。
//   2. fetchActors  —— 以注入的 transport 发起 GET，并把 v11 共享信封解析为
//                      { items, pagination, traceId }，或抛出类型化 ActorListError。
//   3. parseListResponse / toActorListError —— 信封解析与错误映射（正反例）。
//
// 契约依据：docs/reference/raw/trace.tsv V19155、routes.tsv:131、
// app/admin/controller/Actor.php::index、app/common/util/ApiResponse.php、
// app/common/service/ActorListFilter.php、ActorListValidate.php。
// 权限点 `actor.read`；状态码 200/401/403/422。

// 契约路径：GET /admin/actors。菜单与路由接线留给整合人，此处只声明路径。
export const ACTOR_LIST_ENDPOINT = '/admin/actors'

// 后台列表筛选键白名单（ActorListFilter::ALLOWED_KEYS）。未知键 → 422。
export const FILTER_KEYS = ['type_id', 'status', 'level', 'pic', 'wd', 'recycle']

// pic 字段的合法枚举（ActorListFilter::enumOrNull）。
export const PIC_FILTER_VALUES = ['empty', 'external', 'sync_failed']

// 共享信封错误码 → HTTP 状态（ErrorCode::httpStatus）。
const HTTP_STATUS_BY_CODE = {
  validation_failed: 422,
  unauthenticated: 401,
  forbidden: 403,
  not_found: 404
}

// HTTP 状态 → 错误码（无错误信封 body 时的兜底映射）。
const CODE_BY_HTTP_STATUS = {
  401: 'unauthenticated',
  403: 'forbidden',
  404: 'not_found',
  422: 'validation_failed'
}

// 类型化错误：页面据此区分 加载失败 / 无权限 / 参数非法 三种展示。
export class ActorListError extends Error {
  constructor({ code = 'error', httpStatus = 0, message = '', field = null } = {}) {
    super(message || code)
    this.name = 'ActorListError'
    this.code = code
    this.httpStatus = httpStatus
    this.field = field
  }
}

// isStrictUint 与 ActorListFilter::isStrictUint 同一口径：只接受非负整数，
// 字符串不允许前导 0（"0" 本身除外）。
const isStrictUint = (value) => {
  if (typeof value === 'number') {
    return Number.isInteger(value) && value >= 0
  }
  if (typeof value !== 'string' || value === '' || !/^\d+$/.test(value)) {
    return false
  }
  return value === '0' || value[0] !== '0'
}

const isEmpty = (value) => value === null || value === undefined || value === ''

const uintOrNull = (key, value, min, max) => {
  if (isEmpty(value)) return null
  if (!isStrictUint(value)) {
    throw new ActorListError({
      code: 'validation_failed',
      httpStatus: 422,
      field: key,
      message: `${key} 必须是整数`
    })
  }
  const n = Number(value)
  if (n < min || n > max) {
    throw new ActorListError({
      code: 'validation_failed',
      httpStatus: 422,
      field: key,
      message: `${key} 必须在 ${min} 到 ${max} 之间`
    })
  }
  return n
}

const stringOrNull = (key, value, maxLength) => {
  if (isEmpty(value)) return null
  if (typeof value !== 'string') {
    throw new ActorListError({
      code: 'validation_failed',
      httpStatus: 422,
      field: key,
      message: `${key} 必须是字符串`
    })
  }
  const trimmed = value.trim()
  if (trimmed.length > maxLength) {
    throw new ActorListError({
      code: 'validation_failed',
      httpStatus: 422,
      field: key,
      message: `${key} 超出最大长度 ${maxLength}`
    })
  }
  return trimmed
}

// buildQuery 把页面分页状态 + 筛选条件归一化为契约查询参数。
// 输入 { page, perPage, filters }，输出 { page, per_page, ...筛选键 }。
// 未知筛选键 / 越界 / 类型非法一律抛 422 ActorListError（负例入口）。
export function buildQuery({ page = 1, perPage = 20, filters = {} } = {}) {
  const raw = { ...(filters || {}) }
  for (const key of Object.keys(raw)) {
    if (!FILTER_KEYS.includes(key)) {
      throw new ActorListError({
        code: 'validation_failed',
        httpStatus: 422,
        field: key,
        message: `未知查询参数 ${key}`
      })
    }
  }

  const p = uintOrNull('page', page, 1, Number.MAX_SAFE_INTEGER)
  const pp = uintOrNull('per_page', perPage, 1, 100)
  const query = {
    page: p === null ? 1 : p,
    per_page: pp === null ? 20 : pp
  }

  const typeId = uintOrNull('type_id', raw.type_id, 1, 65535)
  if (typeId !== null) query.type_id = typeId

  const status = uintOrNull('status', raw.status, 0, 1)
  if (status !== null) query.status = status

  const level = uintOrNull('level', raw.level, 0, 9)
  if (level !== null) query.level = level

  if (!isEmpty(raw.pic)) {
    if (!PIC_FILTER_VALUES.includes(raw.pic)) {
      throw new ActorListError({
        code: 'validation_failed',
        httpStatus: 422,
        field: 'pic',
        message: `pic 必须是 ${PIC_FILTER_VALUES.join('/')}`
      })
    }
    query.pic = raw.pic
  }

  const wd = stringOrNull('wd', raw.wd, 100)
  if (wd !== null) query.wd = wd

  if (!isEmpty(raw.recycle)) {
    if (raw.recycle === 1 || raw.recycle === '1' || raw.recycle === true) {
      query.recycle = 1
    } else if (raw.recycle === 0 || raw.recycle === '0' || raw.recycle === false) {
      query.recycle = 0
    } else {
      throw new ActorListError({
        code: 'validation_failed',
        httpStatus: 422,
        field: 'recycle',
        message: 'recycle 只能是 0 或 1'
      })
    }
  }

  return query
}

const isEnvelope = (value) =>
  value &&
  typeof value === 'object' &&
  (value.status === 'ok' || value.status === 'error')

// normalizePagination 对齐 ApiResponse::paginated 的 pagination 字段，
// 输出 camelCase 供页面分页组件使用。
const normalizePagination = (pagination) => {
  const p = pagination && typeof pagination === 'object' ? pagination : {}
  const total = Number(p.total) || 0
  const perPage = Number(p.per_page) || 0
  return {
    page: Number(p.page) || 1,
    perPage,
    total,
    totalPages: Number(p.total_pages) || (perPage > 0 ? Math.ceil(total / perPage) : 0)
  }
}

// parseListResponse 解析成功/失败共享信封。
// 兼容两种输入：axios 响应包装（res.data 为信封）或裸信封（便于测试注入）。
export function parseListResponse(res) {
  const envelope = isEnvelope(res) ? res : isEnvelope(res && res.data) ? res.data : null
  if (!envelope) {
    throw new ActorListError({ code: 'invalid_response', message: '响应格式不符合契约' })
  }
  if (envelope.status === 'ok') {
    const data = envelope.data || {}
    return {
      items: Array.isArray(data.items) ? data.items : [],
      pagination: normalizePagination(data.pagination),
      traceId: envelope.trace_id || ''
    }
  }
  throw new ActorListError({
    code: envelope.error || 'error',
    httpStatus: HTTP_STATUS_BY_CODE[envelope.error] || 500,
    message: envelope.message || envelope.error || '请求失败',
    field: envelope.field || null
  })
}

// toActorListError 把任意异常映射为 ActorListError：
// axios 错误（err.response.status + 错误信封 body）→ 类型化错误；
// 已为 ActorListError 则原样返回；无 response（网络错误）→ httpStatus 0。
export function toActorListError(err) {
  if (err instanceof ActorListError) return err
  const response = err && err.response
  const status = response ? Number(response.status) : 0
  const body =
    response && response.data && typeof response.data === 'object' ? response.data : null
  const code =
    body && body.status === 'error' && body.error
      ? body.error
      : CODE_BY_HTTP_STATUS[status] || null
  const message =
    (body && body.message) ||
    (response && response.statusText) ||
    (err && err.message) ||
    '请求失败'
  return new ActorListError({ code: code || 'error', httpStatus: status, message })
}

// fetchActors 以注入的 transport 发起 GET /admin/actors 并解析结果。
// transport 形如共享请求层的 service：({ url, method, params }) => Promise。
export async function fetchActors(transport, query = {}) {
  const params = buildQuery(query)
  let res
  try {
    res = await transport({ url: ACTOR_LIST_ENDPOINT, method: 'get', params })
  } catch (err) {
    throw toActorListError(err)
  }
  return parseListResponse(res)
}
