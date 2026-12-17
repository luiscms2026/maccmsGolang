// CMS admin 网址导航分页列表逻辑（纯函数，无请求、无 Vue、无 DOM）。
//
// 这是 `GET /admin/websites`（网址分页列表，V20392，v11
// app/admin/controller/Website.php::index() + WebsiteService::list()，
// 03-catalog.md A3）的前端镜像：查询参数构建与校验、GVA 管理端响应信封
// 归一化、加载/空/错误/权限状态机。全部可注入、可脱离网络与真实数据独立
// 测试，本模块不伪造任何网址数据。
//
// 契约来源（Go 侧已实现的 HTTP 适配器 server/api/v1/cmsadmin/websites/
// websites.go List，与 v11 一致）：
//   - 查询参数：page(1..1e9) / per_page(1..100) / order(枚举) / recycle(0|1)
//     与筛选键 type_id(1..65535) / level(0..9) / status(0|1 → website.
//     is_locked) / audit(0|1 → website.status) / pic(empty|external|
//     sync_failed) / wd(≤100 且不含格式/控制字符)。未知键 → 422。
//   - v11 的 `repeat` 列表投影（listRepeatData）Go 侧明确未实现（repeat=1
//     返回 500 internal_error），故本模块不发送 `repeat`，避免触发该能力缺口。
//   - 响应：GVA 管理端信封 `{code,data,msg}`（code===0 成功），`data` 为
//     `{items, pagination}`；`items` 元素为列表投影字段（见 WEBSITE_FIELDS，
//     17 列），`pagination` 为 `{page,per_page,total,total_pages}`。失败信封
//     `{code:7,data:{error},msg}` 配 HTTP 401/403/422/5xx。

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const MAX_TYPE_ID = 65535
export const MAX_LEVEL = 9
export const MAX_WD_LENGTH = 100

// website.status（审核/收录）语义：0=待审/未收录 1=已审/已收录（v11
// WebsiteListFilter 文档 + website.StatusPending/StatusApproved）。
export const STATUS_PENDING = 0
export const STATUS_APPROVED = 1

// website.is_locked 语义：0=正常（未锁定）1=已锁定（采集不覆盖）。
export const UNLOCKED = 0
export const LOCKED = 1

// website.status → `audit` 查询参数；website.is_locked → `status` 查询参数
// （v11 的命名有意如此：`status` 参数过滤 is_locked 列，`audit` 参数过滤
// status 列，见 WebsiteListFilter 类文档）。前端 UI 字段名与查询参数一致。
export const ALLOWED_ORDERS = Object.freeze([
  'updated_at',
  'id',
  'hits',
  'hits_day',
  'hits_week',
  'hits_month'
])
export const DEFAULT_ORDER = 'updated_at'

export const ALLOWED_PIC = Object.freeze(['empty', 'external', 'sync_failed'])

// 列表投影字段（Go websiteListItemView / v11 WebsiteService::list 的 field
// 子集）。normalizeWebsite 只透传这些列，绝不发明其它列。
export const WEBSITE_FIELDS = Object.freeze([
  'id',
  'type_id',
  'type_id_1',
  'name',
  'en',
  'status',
  'sort',
  'level',
  'is_locked',
  'jump_url',
  'pic',
  'hits',
  'hits_day',
  'hits_week',
  'hits_month',
  'updated_at',
  'recycled_at'
])

// GVA Casbin 拒绝文案（server/api/v1/cmsadmin/websites/websites.go
// authorized → writeError 403 forbidden "权限不足"）。HTTP 200 上出现
// code===7 且 msg 为此文案且无机器码时视为权限拒绝。
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- 原语 -------------------------------------------------------------------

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

// isStrictUint 镜像 v11 WebsiteListFilter::isStrictUint：非负整数，或「不含
// 前导零」的数字串（"0" 本身除外）。
function isStrictUint(value) {
  if (typeof value === 'number') return Number.isInteger(value) && value >= 0
  if (typeof value === 'string') return /^(0|[1-9][0-9]*)$/.test(value)
  return false
}

// toPositiveInt 返回 v 作为正整数，否则 null（服务端对 page/per_page/type_id
// 一律拒绝 0 与非整数）。
function toPositiveInt(v) {
  if (isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// uintInRange 把 v 校验为 [min,max] 的非负整数，否则 null。
function uintInRange(v, min, max) {
  if (!isStrictUint(v)) return null
  const n = Number(v)
  return n >= min && n <= max ? n : null
}

// hasDisallowedChar 镜像 v11 FormatCharGuard::hasDisallowedChar：ASCII 控制
// 字符、DEL、Unicode 行/段分隔符与 Cf 格式类别，但放行 ZWNJ/ZWJ/SHY。
// 用 String.raw + RegExp 构造，避免把控制字符写进源码字面量。
const DISALLOWED_CHAR_RE = new RegExp(
  String.raw`[\x00-\x1F\x7F\u2028\u2029]|(?!\u200C|\u200D|\u00AD)\p{Cf}`,
  'u'
)

export function hasDisallowedChar(value) {
  return DISALLOWED_CHAR_RE.test(String(value))
}

// ---- 行归一化 -----------------------------------------------------------------

// normalizeWebsite 把一行服务端投影映射为带类型与安全默认值的视图行：
// 缺失/null 字段不会让表格渲染崩溃，未知列（created_at/sub/remarks 等）永不
// 透出。非对象行返回 null，由调用方丢弃。
export function normalizeWebsite(row) {
  if (!row || typeof row !== 'object') return null
  const status = asInt(row.status)
  const isLocked = asInt(row.is_locked)
  const recycled = row.recycled_at === null || row.recycled_at === undefined
    ? null
    : asString(row.recycled_at)
  return {
    id: asInt(row.id),
    type_id: asInt(row.type_id),
    type_id_1: asInt(row.type_id_1),
    name: asString(row.name),
    en: asString(row.en),
    status,
    statusLabel: statusLabel(status),
    sort: asInt(row.sort),
    level: asInt(row.level),
    is_locked: isLocked,
    lockedLabel: lockedLabel(isLocked),
    jump_url: asString(row.jump_url),
    pic: asString(row.pic),
    hits: asInt(row.hits),
    hits_day: asInt(row.hits_day),
    hits_week: asInt(row.hits_week),
    hits_month: asInt(row.hits_month),
    updated_at: asString(row.updated_at),
    recycled_at: recycled
  }
}

// statusLabel 映射 website.status（审核/收录）为展示文本。
export function statusLabel(status) {
  const s = Number(status)
  if (s === STATUS_APPROVED) return '已审核'
  if (s === STATUS_PENDING) return '待审核'
  return '未知'
}

export function statusTagType(status) {
  return Number(status) === STATUS_APPROVED ? 'success' : 'info'
}

// lockedLabel 映射 website.is_locked（锁定）为展示文本。
export function lockedLabel(isLocked) {
  const s = Number(isLocked)
  if (s === LOCKED) return '已锁定'
  if (s === UNLOCKED) return '正常'
  return '未知'
}

export function lockedTagType(isLocked) {
  return Number(isLocked) === LOCKED ? 'warning' : 'success'
}

// orderLabel 映射 v11 WebsiteListValidate 的 order 枚举为展示文本。
export function orderLabel(order) {
  const labels = {
    updated_at: '更新时间',
    id: 'ID',
    hits: '总点击',
    hits_day: '今日点击',
    hits_week: '本周点击',
    hits_month: '本月点击'
  }
  return labels[order] || order
}

// ---- 查询参数构建（白名单） ----------------------------------------------------

// optionalUint 校验一个可选 uint 筛选值：缺省/null/'' 返回 null（不发送）；
// 非法或越界返回 undefined 表示「出错」。区分「未填」与「出错」由调用方记录
// error 并收集。
function optionalUint(v, field, min, max, label) {
  if (v === undefined || v === null || v === '') return { present: false, value: null }
  const n = uintInRange(v, min, max)
  if (n === null) {
    return { present: true, error: { field, message: label } }
  }
  return { present: true, value: n }
}

// optionalEnum 校验一个可选枚举筛选值。
function optionalEnum(v, field, allowed, label) {
  if (v === undefined || v === null || v === '') return { present: false, value: null }
  if (typeof v !== 'string' || !allowed.includes(v)) {
    return { present: true, error: { field, message: label } }
  }
  return { present: true, value: v }
}

// optionalWd 校验可选关键词：去首尾空白，≤MAX_WD_LENGTH 且不含格式/控制字符。
function optionalWd(v) {
  if (v === undefined || v === null || v === '') return { present: false, value: null }
  if (typeof v !== 'string') {
    return { present: true, error: { field: 'wd', message: 'wd 必须是字符串' } }
  }
  const trimmed = v.trim()
  if (trimmed.length > MAX_WD_LENGTH || hasDisallowedChar(trimmed)) {
    return {
      present: true,
      error: { field: 'wd', message: `wd 不能超过 ${MAX_WD_LENGTH} 字符且不能包含控制字符` }
    }
  }
  return { present: true, value: trimmed }
}

// buildQuery 校验并白名单化查询参数，只产出合法键，杜绝把未知键发出去
// （服务端对未知键 422）。返回：
//   { ok: true,  query: {...}, errors: [] }
//   { ok: false, query: null, errors: [{field, message}] }
//
// 入参字段（与页面 state.query 一致）：
//   page, perPage, order, recycle, typeId, level, status(→is_locked),
//   audit(→status), pic, wd
export function buildQuery(input = {}) {
  const errors = []

  // page/perPage 仅在 undefined 时触发默认值（与 sites 参考一致）；null 是非法输入。
  const p = toPositiveInt(input.page === undefined ? DEFAULT_PAGE : input.page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  }

  const pp = toPositiveInt(input.perPage === undefined ? DEFAULT_PER_PAGE : input.perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  }

  const order = input.order === undefined || input.order === null || input.order === ''
    ? DEFAULT_ORDER
    : input.order
  if (typeof order !== 'string' || !ALLOWED_ORDERS.includes(order)) {
    errors.push({ field: 'order', message: 'order 取值不合法' })
  }

  // recycle：0|1，缺省 0；接受布尔（el-switch 直接产出布尔）。
  let recycle = 0
  if (input.recycle !== undefined && input.recycle !== null && input.recycle !== '') {
    const r = input.recycle
    if (r === 1 || r === '1' || r === true) recycle = 1
    else if (r === 0 || r === '0' || r === false) recycle = 0
    else errors.push({ field: 'recycle', message: 'recycle 只能是 0 或 1' })
  }

  const typeId = optionalUint(input.typeId, 'type_id', 1, MAX_TYPE_ID, `type_id 必须是 1 到 ${MAX_TYPE_ID} 的整数`)
  const level = optionalUint(input.level, 'level', 0, MAX_LEVEL, `level 必须是 0 到 ${MAX_LEVEL} 的整数`)
  const status = optionalUint(input.status, 'status', 0, 1, 'status 只能是 0 或 1')
  const audit = optionalUint(input.audit, 'audit', 0, 1, 'audit 只能是 0 或 1')
  const pic = optionalEnum(input.pic, 'pic', ALLOWED_PIC, 'pic 取值不合法')
  const wd = optionalWd(input.wd)

  for (const r of [typeId, level, status, audit, pic, wd]) {
    if (r.error) errors.push(r.error)
  }

  if (errors.length) return { ok: false, query: null, errors }

  const query = { page: p, per_page: pp, order, recycle }
  if (typeId.value !== null) query.type_id = typeId.value
  if (level.value !== null) query.level = level.value
  if (status.value !== null) query.status = status.value
  if (audit.value !== null) query.audit = audit.value
  if (pic.value !== null) query.pic = pic.value
  if (wd.value !== null && wd.value !== '') query.wd = wd.value

  return { ok: true, query, errors: [] }
}

// ---- GVA 管理端信封 ------------------------------------------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError 从 GVA 失败信封的 `data` 取 v11 机器码（如
// {code:7,data:{error:"forbidden"},msg}）。data 为 null（401）或空对象
// （Casbin 拒绝）时无机器码。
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

// parseListData 严格解析 `{items, pagination}`：缺 items 或 pagination 视为
// invalid_response，绝不静默退化成空成功列表。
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
  const items = data.items.map(normalizeWebsite).filter((row) => row !== null)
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

// parseGvaListResponse 解析共享请求层在 2xx 上 resolve 出的信封：
//   - {code:0, data:{items,pagination}, msg} → 成功列表
//   - {code:7, data:{error}, msg}             → 业务失败（HTTP 200）
//   - 裸 axios response（无数字 code）        → 防御式解析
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

// parseHttpError 映射 axios 风格的拒绝到同一归一化形状。GVA 失败信封是
// {code:7, data:{error}|null, msg}；401/403/422 在有机器码时优先取机器码，
// 否则按 HTTP 状态推导；无 response（网络失败）映射为 network。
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

// ---- 列表状态机（可注入 fetch，脱离 Vue 测试） ----------------------------------

// createListModel 驱动页面的加载/空/错误/权限状态。fetchPage 注入：接收
// buildQuery 产出的 query 对象，必须 resolve 到 parseGvaListResponse/
// parseHttpError 的归一化结果。state 可由调用方提供（Vue reactive），模型
// 直接改同一对象；否则新建普通对象（测试用）。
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
        order: DEFAULT_ORDER,
        recycle: 0,
        typeId: null,
        level: null,
        status: null,
        audit: null,
        pic: '',
        wd: ''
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
      // 仅实际权限拒绝进入 dedicated forbidden 状态；401 已由共享请求层
      // 跳登录，这里防御性落到通用错误态。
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

// ---- 展示辅助 -------------------------------------------------------------------

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
