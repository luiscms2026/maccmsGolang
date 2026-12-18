// CMS admin 资源站（collect）列表纯逻辑（无请求、无 Vue、无 DOM）。
//
// 前端镜像 `GET /admin/collects`（v11 `app/admin/controller/Collect.php::
// index()`，trace V25906，10-collect.md A1）。端点只接受分页键 `page` /
// `per_page`（其余查询键被忽略，服务端 pageParams 只读这两个键），由 v11
// Pagination 校验（page ∈ [1, 1e9]、per_page ∈ [1, 100]，缺省 1/20），返回
// `{items, pagination}`，每行是 collectcfg.Item 的掩码视图（appkey 恒为
// SecretMask，绝不回传明文）。
//
// 管理端信封与错误契约见 server/api/v1/collect/collects/collects.go 的
// writeError/response.OkWithData：成功 `{code:0, data:{items,pagination}, msg}`
// （code===0），错误 `{code:7, data:{error}, msg}`，HTTP 状态码 401/403/422/
// 404/500 与机器码（forbidden/unauthorized/validation_failed/not_found/
// internal_error）分离。Casbin 拒绝是 HTTP 403 + code 7 + msg「权限不足」。
//
// 全部可注入、纯数据，可用 node:test 在无网络/无真实 store/无 Element Plus
// 下驱动与测试。本模块不伪造任何资源站数据。

// ---- 分页契约（app/common/validate/Pagination.php + collectcfg pageMax）----

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// ---- collect 枚举（collectcfg/dedupe 与 10-collect.md）--------------------

// collect.type（CollectService::assertType）：1=JSON / 2=XML。
export const TYPE_JSON = 1
export const TYPE_XML = 2

// collect.mid（CollectService::ALLOWED_MID，dedupe.Mid*）。
export const MID_VOD = 1
export const MID_ART = 2
export const MID_ACTOR = 8
export const MID_ROLE = 9
export const MID_WEBSITE = 11
export const MID_MANGA = 12

// collect.opt（CollectIngestService）：0 都做（新增+更新）/ 1 只新增 / 2 只更新。
export const OPT_ALL = 0
export const OPT_INSERT_ONLY = 1
export const OPT_UPDATE_ONLY = 2

// collect.check_status（CollectCheckStatus）：0 未知（历史初始）/ 1 正常 / 2 失败。
export const CHECK_UNKNOWN = 0
export const CHECK_OK = 1
export const CHECK_FAILED = 2

// collect.urlrole：0 替换 / 1 并集去重（mergeSources）。
export const URLROLE_REPLACE = 0
export const URLROLE_MERGE = 1

// appkey 掩码占位（collectcfg.SecretMask）。服务端已掩码，前端只做透传，
// 并把它当作「未修改」——但本卡只有列表，不写回。
export const SECRET_MASK = '********'

// 列表行白名单（collectcfg.Item / collects.go collectView 的 24 个字段）。
// 页面与测试共享同一字段来源，其它列一律不发明。
export const COLLECT_FIELDS = Object.freeze([
  'id',
  'name',
  'url',
  'type',
  'mid',
  'appid',
  'appkey',
  'param',
  'filter',
  'filter_from',
  'filter_year',
  'opt',
  'sync_pic_opt',
  'binding',
  'inrule',
  'uprule',
  'urlrole',
  'check_status',
  'checked_at',
  'check_latency_ms',
  'check_error',
  'created_at',
  'updated_at'
])

// GVA Casbin 拒绝文案（server/middleware/casbin_rbac.go）与粗粒度点拒绝
// （collects.go writeError）。code===7 且 msg 为此文案时是权限拒绝。
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- 基础工具 -------------------------------------------------------------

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

// asStringArray 把服务端 JSON 数组安全归一为字符串数组（null → []）。
function asStringArray(v) {
  if (!Array.isArray(v)) return []
  return v.map((x) => (x === null || x === undefined ? '' : String(x)))
}

// asIntArray 把服务端 JSON 数组安全归一为整数数组（null → []）。
function asIntArray(v) {
  if (!Array.isArray(v)) return []
  return v.map(asInt)
}

// asStringMap 把 binding（map[string]int64）安全归一为 {远程名: 本站 type_id}，
// 值做整数归一。null → {}。
function asStringMap(v) {
  if (!v || typeof v !== 'object' || Array.isArray(v)) return {}
  const out = {}
  for (const k of Object.keys(v)) {
    out[k] = asInt(v[k])
  }
  return out
}

// toPositiveInt：v 为正整数时返回该整数，否则 null。分页由 el-pagination 以
// 数字驱动，测试或防御性调用可能传纯数字字符串；其它形态非法（服务端会 422）。
function toPositiveInt(v) {
  if (isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// ---- 行归一化 -------------------------------------------------------------

// normalizeCollect 把一行服务端数据归一为类型化字段 + 安全缺省，使缺失/null
// 字段绝不击穿表格渲染，且未知列（如明文密钥、内部字段）绝不透出。非对象行
// 返回 null，供调用方丢弃畸形行。
export function normalizeCollect(row) {
  if (!row || typeof row !== 'object') return null
  const type = asInt(row.type)
  const mid = asInt(row.mid)
  const opt = asInt(row.opt)
  const checkStatus = asInt(row.check_status)
  return {
    id: asInt(row.id),
    name: asString(row.name),
    url: asString(row.url),
    type,
    typeLabel: typeLabel(type),
    typeTagType: typeTagType(type),
    mid,
    midLabel: midLabel(mid),
    appid: asString(row.appid),
    appkey: asString(row.appkey),
    param: asString(row.param),
    filter: asInt(row.filter),
    filter_from: asStringArray(row.filter_from),
    filter_year: asIntArray(row.filter_year),
    opt,
    optLabel: optLabel(opt),
    sync_pic_opt: asInt(row.sync_pic_opt),
    binding: asStringMap(row.binding),
    inrule: asStringArray(row.inrule),
    uprule: asStringArray(row.uprule),
    urlrole: asInt(row.urlrole),
    check_status: checkStatus,
    checkStatusLabel: checkStatusLabel(checkStatus),
    checkStatusTagType: checkStatusTagType(checkStatus),
    checked_at: row.checked_at == null ? '' : asString(row.checked_at),
    check_latency_ms: row.check_latency_ms == null ? null : asInt(row.check_latency_ms),
    check_error: asString(row.check_error),
    created_at: asString(row.created_at),
    updated_at: asString(row.updated_at)
  }
}

// ---- 枚举文案/标签 ---------------------------------------------------------

// typeLabel 映射 collect.type → 展示文案。
export function typeLabel(v) {
  const t = Number(v)
  if (t === TYPE_JSON) return 'JSON'
  if (t === TYPE_XML) return 'XML'
  return '未知'
}

export function typeTagType(v) {
  const t = Number(v)
  if (t === TYPE_JSON) return 'success'
  if (t === TYPE_XML) return 'warning'
  return 'info'
}

// midLabel 映射 collect.mid → 内容类型文案。
export function midLabel(v) {
  const m = Number(v)
  switch (m) {
    case MID_VOD:
      return '影片'
    case MID_ART:
      return '文章'
    case MID_ACTOR:
      return '演员'
    case MID_ROLE:
      return '角色'
    case MID_WEBSITE:
      return '站点'
    case MID_MANGA:
      return '漫画'
    default:
      return '未知'
  }
}

// optLabel 映射 collect.opt → 采集方式文案。
export function optLabel(v) {
  const o = Number(v)
  if (o === OPT_ALL) return '新增+更新'
  if (o === OPT_INSERT_ONLY) return '只新增'
  if (o === OPT_UPDATE_ONLY) return '只更新'
  return '未知'
}

// checkStatusLabel 映射 collect.check_status → 健康文案。
export function checkStatusLabel(v) {
  const s = Number(v)
  if (s === CHECK_OK) return '正常'
  if (s === CHECK_FAILED) return '失败'
  return '未知'
}

export function checkStatusTagType(v) {
  const s = Number(v)
  if (s === CHECK_OK) return 'success'
  if (s === CHECK_FAILED) return 'danger'
  return 'info'
}

// urlroleLabel 映射 collect.urlrole → 播放源合并策略文案。
export function urlroleLabel(v) {
  const u = Number(v)
  if (u === URLROLE_MERGE) return '并集去重'
  if (u === URLROLE_REPLACE) return '替换'
  return '未知'
}

// ---- 查询构建（page/per_page 白名单）--------------------------------------

// buildQuery 校验 page/per_page 并产出 wire 形状。只输出两个白名单键，杂散键
// 绝不会被发送（服务端 pageParams 会忽略但防御性保持干净）。
//
// 返回 { ok:true, query:{page, per_page}, errors:[] } 或
//      { ok:false, query:null, errors:[{field,message}] }。
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE } = {}) {
  const errors = []

  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  }

  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  }

  if (errors.length) return { ok: false, query: null, errors }

  return { ok: true, query: { page: p, per_page: pp }, errors: [] }
}

// ---- 响应信封（GVA 管理端信封）--------------------------------------------

// 共享请求层（web/src/utils/request.js）把成功的 GVA 响应 resolve 为
// `response.data` —— 即 `{code:0, data, msg}` —— 并在非 2xx 时以 axios 拒绝，
// 其 `error.response.data` = `{code:7, data, msg}`。归一化结果恒为：
//   { ok:true, items:[], pagination:{page, per_page, total, total_pages} }
//   { ok:false, code:'<机器码>', message:'<文案>', httpStatus }
//
// 管理端信封无 trace_id，故不携带。

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError 从 GVA 错误体 `data` 取机器码（如 `{code:7, data:{error:
// "forbidden"}, msg}`）。`data` 可能为 null（JWT 401）或空对象（Casbin 拒绝），
// 此时无机器码。
function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

// statusCode 仅在缺少机器码时按 HTTP 状态推导。`not_found` 这类机器码只从 GVA
// 信封的 data.error 提取（readMachineError），裸状态码 404 仍归为 http_404。
function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  return `http_${status}`
}

// parseListData 严格解析 GVA `data` 负载 `{items, pagination}`。缺 items/非数组
// 或缺 pagination 一律 invalid_response，绝不静默退化为空成功。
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
  const items = data.items.map(normalizeCollect).filter((row) => row !== null)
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

// parseGvaListResponse 解析共享请求层对 2xx 的 resolve 结果：
//   - `{code:0, data:{items,pagination}, msg}` → 成功列表
//   - `{code:7, data:{error}, msg}`             → 业务错误（HTTP 200）
//   - 原始 axios `response`（body 无数值 code） → 防御性解析
export function parseGvaListResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    // 无 GVA 信封（裸负载或非 GVA body）。直接按负载解析；parseListData 会拒绝
    // 一切非 {items,pagination} 形态。
    return parseListData(envelope)
  }
  if (envelope.code === 0) {
    return parseListData(envelope.data)
  }
  // 2xx 上 code !== 0：业务/中间件失败。Casbin 拒绝以 HTTP 200 + code 7 + msg
  // 「权限不足」到达（无机器码）。
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

// parseHttpError 把 axios 拒绝归一化为同一形状。GVA 错误体 `{code:7, data:{error}
// |null, msg}`；401/403/422 在 handler 设置机器码时带 `data.error`，否则按 HTTP
// 状态推导。网络失败（无 response）映射为 `network`。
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
  // 非 GVA 错误体（纯文本/反向代理）：按状态码回退。
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// ---- 列表状态机（可注入 fetch，无需 Vue 即可测试）-------------------------

// createListModel 驱动页面的 加载/空/错误/权限 状态。`fetchPage` 注入：接收构建
// 好的 query 对象并 resolve 为 parseGvaListResponse/parseHttpError 的归一化结果。
// `state` 可由调用方提供（如 Vue reactive），使模型就地改动模板观察的同一对象；
// 否则创建普通对象（供测试使用）。
export function createListModel({ fetchPage, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | success | empty | error | forbidden
      items: [],
      pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
      error: null, // { code, message }
      query: {
        page: DEFAULT_PAGE,
        perPage: DEFAULT_PER_PAGE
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
      // 只有真正的权限拒绝进入 forbidden 状态。401 已由共享请求层重定向登录，
      // 这里退回通用错误态（纯防御）。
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

// ---- 展示工具 -------------------------------------------------------------

// formatErrorTitle 组合错误态警示标题。GVA 管理端信封把文案放在 msg，映射到
// error.message；本信封无 trace_id。
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
