// CMS admin mall (goods + orders) logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of GET/POST/PUT/DELETE /admin/mall/goods and GET
// /admin/mall/orders (v11 app/admin/controller/MallGoods.php::index/store/
// update/destroy/batchDestroy + MallOrder.php::index). Goods write body is
// {name, type, points, stock, sort, status, ext} (name/type/points/stock
// required); goods list filters status/type/wd; orders list filters
// status/user_id.
//
// Everything is injectable and pure data, testable with node:test.

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const PAGE_MAX = 1000000000
export const MAX_IDS = 1000

// mall_goods.type values (v11 MallGoodsService GOODS_TYPES).
export const GOODS_TYPES = Object.freeze(['vip', 'card', 'download_quota', 'entity'])
export const GOODS_TYPE_LABELS = Object.freeze({
  vip: '会员',
  card: '卡券',
  download_quota: '下载配额',
  entity: '实体商品'
})
export const GOODS_TYPE_OPTIONS = Object.freeze(
  GOODS_TYPES.map((value) => ({ value, label: GOODS_TYPE_LABELS[value] }))
)

// mall_goods.status: 0=下架 1=上架.
export const GOODS_STATUS_OFF = 0
export const GOODS_STATUS_ON = 1
export const GOODS_STATUS_LABELS = Object.freeze({ 0: '下架', 1: '上架' })
export const GOODS_STATUS_OPTIONS = Object.freeze(
  Object.entries(GOODS_STATUS_LABELS).map(([value, label]) => ({
    value: Number(value),
    label
  }))
)

// mall_order.status: 0=待发放 1=已完成 2=已取消.
export const ORDER_STATUS_LABELS = Object.freeze({ 0: '待发放', 1: '已完成', 2: '已取消' })
export const ORDER_STATUS_OPTIONS = Object.freeze(
  Object.entries(ORDER_STATUS_LABELS).map(([value, label]) => ({
    value: Number(value),
    label
  }))
)

export const PERMISSION_DENIED_MSG = '权限不足'

// ---- helpers -----------------------------------------------------------------

const asString = (v) => (typeof v === 'string' ? v : v === null || v === undefined ? '' : String(v))
const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

function toPositiveInt(v) {
  if (Number.isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

function toNonNegativeInt(v) {
  if (v === null || v === undefined || v === '') return null
  if (Number.isInteger(v)) return v >= 0 ? v : undefined
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return Number.isSafeInteger(n) && n >= 0 ? n : undefined
  }
  return undefined
}

// ---- goods list query ---------------------------------------------------------

export function buildGoodsQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, status = null, type = '', wd = '' } = {}) {
  const errors = []
  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })

  const query = { page: p, per_page: pp }

  const st = toNonNegativeInt(status)
  if (st === undefined) errors.push({ field: 'status', message: 'status 只能是非负整数' })
  else if (st !== null) query.status = st

  const t = asString(type).trim()
  if (t !== '') query.type = t

  const w = asString(wd).trim()
  if (w !== '') {
    if (runeCount(w) > 100) errors.push({ field: 'wd', message: 'wd 不能超过 100 个字符' })
    else query.wd = w
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// ---- orders list query --------------------------------------------------------

export function buildOrdersQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, status = null, userId = null } = {}) {
  const errors = []
  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })

  const query = { page: p, per_page: pp }

  const st = toNonNegativeInt(status)
  if (st === undefined) errors.push({ field: 'status', message: 'status 只能是非负整数' })
  else if (st !== null) query.status = st

  const uid = toNonNegativeInt(userId)
  if (uid === undefined) errors.push({ field: 'user_id', message: 'user_id 只能是非负整数' })
  else if (uid !== null) query.user_id = uid

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// ---- goods form validation ----------------------------------------------------

// validateGoods validates the goods write body. Required: name (non-empty),
// type (one of GOODS_TYPES), points/stock (non-negative int). Optional:
// sort (int), status (0/1), ext (object).
export function validateGoods(input = {}) {
  const errors = []
  const name = asString(input.name)
  if (name.trim() === '') errors.push({ field: 'name', message: 'name 不能为空' })

  const type = asString(input.type)
  if (!GOODS_TYPES.includes(type)) errors.push({ field: 'type', message: 'type 必须是 vip/card/download_quota/entity' })

  const points = toNonNegativeInt(input.points)
  if (points === undefined || points === null) errors.push({ field: 'points', message: 'points 必须是非负整数' })

  const stock = toNonNegativeInt(input.stock)
  if (stock === undefined || stock === null) errors.push({ field: 'stock', message: 'stock 必须是非负整数' })

  let sort = 0
  if (input.sort !== undefined && input.sort !== null && input.sort !== '') {
    const s = toNonNegativeInt(input.sort)
    if (s === undefined) errors.push({ field: 'sort', message: 'sort 必须是非负整数' })
    else sort = s
  }

  let status = GOODS_STATUS_ON
  if (input.status !== undefined && input.status !== null && input.status !== '') {
    const st = toNonNegativeInt(input.status)
    if (st === undefined || (st !== 0 && st !== 1)) errors.push({ field: 'status', message: 'status 只能是 0 或 1' })
    else status = st
  }

  const ext = input.ext && typeof input.ext === 'object' && !Array.isArray(input.ext) ? input.ext : {}

  if (errors.length) return { ok: false, body: null, errors }
  return {
    ok: true,
    body: { name: name.trim(), type, points, stock, sort, status, ext },
    errors: []
  }
}

export function validateDeleteIds(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: '请选择要删除的商品' }] }
  }
  if (ids.length > MAX_IDS) return { ok: false, ids: [], errors: [{ field: 'ids', message: `ids 不能超过 ${MAX_IDS} 条` }] }
  const clean = []
  for (const v of ids) {
    const n = Number(v)
    if (!Number.isSafeInteger(n) || n <= 0) return { ok: false, ids: [], errors: [{ field: 'ids', message: 'ids 必须是正整数' }] }
    clean.push(n)
  }
  return { ok: true, ids: clean, errors: [] }
}

// ---- normalization -------------------------------------------------------------

export function goodsTypeLabel(t) {
  const s = asString(t)
  return GOODS_TYPE_LABELS[s] !== undefined ? GOODS_TYPE_LABELS[s] : s || '-'
}

export function goodsStatusLabel(s) {
  const n = asInt(s)
  return GOODS_STATUS_LABELS[n] !== undefined ? GOODS_STATUS_LABELS[n] : '未知'
}

export function orderStatusLabel(s) {
  const n = asInt(s)
  return ORDER_STATUS_LABELS[n] !== undefined ? ORDER_STATUS_LABELS[n] : '未知'
}

export function normalizeGoods(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    name: asString(row.name),
    type: asString(row.type),
    typeLabel: goodsTypeLabel(row.type),
    points: asInt(row.points),
    stock: asInt(row.stock),
    sort: asInt(row.sort),
    status: asInt(row.status),
    statusLabel: goodsStatusLabel(row.status),
    ext: row.ext && typeof row.ext === 'object' ? row.ext : {},
    createdAt: row.created_at === null || row.created_at === undefined ? '' : asString(row.created_at),
    updatedAt: row.updated_at === null || row.updated_at === undefined ? '' : asString(row.updated_at)
  }
}

export function normalizeOrder(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    userId: asInt(row.user_id),
    goodsId: asInt(row.goods_id),
    goodsName: asString(row.goods_name),
    goodsTypeLabel: goodsTypeLabel(row.goods_type),
    points: asInt(row.points),
    quantity: asInt(row.quantity),
    status: asInt(row.status),
    statusLabel: orderStatusLabel(row.status),
    completedAt: row.completed_at === null || row.completed_at === undefined ? '' : asString(row.completed_at),
    createdAt: row.created_at === null || row.created_at === undefined ? '' : asString(row.created_at)
  }
}

// ---- envelope parsing -----------------------------------------------------------

function unwrapBody(resp) {
  if (!resp || typeof resp !== 'object') return resp
  if ('data' in resp && (resp.headers !== undefined || resp.config !== undefined)) return resp.data
  return resp
}

function makeError(code, message, httpStatus = 200) {
  return { ok: false, code, message, httpStatus }
}

function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string' ? data.error : null
}

export function parseListResponse(resp, normalize, httpStatus = 200) {
  const body = unwrapBody(resp)
  const envelope = body && typeof body === 'object' && typeof body.code === 'number' ? body : body
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code !== 0) {
    const machine = readMachineError(envelope.data)
    const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
    return makeError(machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error'), message, httpStatus)
  }
  const data = envelope.data
  if (!data || typeof data !== 'object' || !Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const p = data.pagination || {}
  return {
    ok: true,
    items: data.items.map(normalize).filter((r) => r !== null),
    pagination: {
      page: Number(p.page ?? DEFAULT_PAGE),
      per_page: Number(p.per_page ?? DEFAULT_PER_PAGE),
      total: Number(p.total ?? 0),
      total_pages: Number(p.total_pages ?? 0)
    },
    error: null
  }
}

export function parseMutationResponse(resp, httpStatus = 200) {
  const body = unwrapBody(resp)
  const envelope = body && typeof body === 'object' && typeof body.code === 'number' ? body : body
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code !== 0) {
    const machine = readMachineError(envelope.data)
    const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
    return makeError(machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error'), message, httpStatus)
  }
  return { ok: true, data: envelope.data && typeof envelope.data === 'object' ? envelope.data : {}, error: null }
}

export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) return makeError('network', '网络请求失败', 0)
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message = typeof data.msg === 'string' && data.msg ? data.msg : resp.statusText || '请求失败'
    return makeError(machine || (status === 403 ? 'forbidden' : `http_${status}`), message, status)
  }
  return makeError(status === 403 ? 'forbidden' : `http_${status}`, resp.statusText || '请求失败', status)
}

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
