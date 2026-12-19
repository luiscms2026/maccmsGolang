// D18 优惠券后台 CRUD（GET/POST/PUT/DELETE /admin/coupons*）纯逻辑。
//
// 本模块是 v11 后台接口的「前端镜像」：分页查询参数、筛选键白名单、分页响应
// 形状、条目字段白名单、写表单校验与载荷构造、错误分类与视图状态机。全部为
// 纯函数（不碰 Vue、DOM、网络、存储），由 couponsLogic.test.js 直接驱动，无需
// 真实后端即可验证契约。
//
// 契约依据（只读 PHP/Go 参考，均为合成数据）：
//   - server/api/v1/points/couponadmin/handler.go —— 五路由 + GVA 信封
//   - server/service/points/couponadmin/decode.go —— 查询键白名单与逐字段规则
//   - server/service/points/couponadmin/admin.go —— 写校验 / normalizeWrite /
//     targetField / nullableDatetime / jsonIntAtLeast
//   - server/service/points/coupon/coupon.go —— type/value/scene/时间窗共享门槛
//   - app/admin/controller/Coupon.php / CouponService.php —— v11 行为对齐
//
// 响应信封：Go 后台沿用 GVA 信封 {code, data, msg}，data 为 {items, pagination}；
// 错误时 {code:7, data:{error:机器码}, msg}。unwrapData 同时容忍 v11 原生信封
// {status, data, trace_id}，便于整合人接线时切换。

// ---- 分页与长度边界（与 v11 校验一致） ----
export const PAGE_DEFAULT = 1
export const PAGE_MAX = 1000000000
export const PER_PAGE_DEFAULT = 20
export const PER_PAGE_MAX = 100

export const NAME_MAX = 100 // 券名 ≤100 码点
export const WD_MAX = 100 // 关键词 ≤100 码点

export const ID_MAX = 4294967295 // 批量删除单 id 上限（uint32）
export const BATCH_MAX = 1000 // 批量删除 ids 数量上限
export const MIN_TARGET_GROUP_ID = 3 // scene=vip target.groups 仅限 ≥3（1/2 为游客/普通）

// INT64_MAX 是 Go int64 上限，镜像 jsonIntAtLeast 的 strconv.ParseInt(…, 64) 上界。
const INT64_MAX = 9223372036854775807n

// ---- 枚举（与 coupon 包常量对齐） ----
export const COUPON_TYPE = Object.freeze({ AMOUNT: 'amount', DISCOUNT: 'discount' })
export const COUPON_SCENE = Object.freeze({ ALL: 'all', RECHARGE: 'recharge', VIP: 'vip' })
export const COUPON_STATUS = Object.freeze({ DISABLED: 0, ENABLED: 1 })
export const COUPON_VALIDITY = Object.freeze({ ACTIVE: 'active', EXPIRED: 'expired' })

export const VIP_LONG_WHITELIST = Object.freeze(['day', 'week', 'month', 'year'])

// ---- 视图状态 ----
export const VIEW_STATE = Object.freeze({
  LOADING: 'loading',
  PERMISSION: 'permission',
  ERROR: 'error',
  EMPTY: 'empty',
  READY: 'ready'
})

// ---- 错误类别（classifyError 的 kind） ----
export const ERROR_KIND = Object.freeze({
  FORBIDDEN: 'forbidden',
  UNAUTHORIZED: 'unauthorized',
  NOT_FOUND: 'not_found',
  VALIDATION: 'validation',
  NETWORK: 'network',
  SERVER: 'server',
  UNKNOWN: 'unknown'
})

// 优惠券条目字段白名单（v11 CouponService::format + couponDTO 的返回键）。
export const COUPON_FIELDS = Object.freeze([
  'id',
  'name',
  'type',
  'value',
  'min_price',
  'scene',
  'target',
  'total',
  'received',
  'used',
  'per_user',
  'start_at',
  'end_at',
  'status',
  'created_at'
])

// ---- 基础工具 ----

// toInt 严格化：仅接受真正的整数数字或可无损解析的十进制数字字符串；
// 布尔/浮点小数/非数字一律回退 fallback（收紧 Number() 宽松转换，服务端
// 对 total/per_user/ids 只认严格整数）。
const toInt = (v, fallback) => {
  if (typeof v === 'number' && Number.isInteger(v)) return v
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return Number.isSafeInteger(n) ? n : fallback
  }
  return fallback
}

const toStr = (v) => (typeof v === 'string' ? v : v == null ? '' : String(v))

const isPresent = (v) => v !== undefined && v !== null && v !== ''

// isStrictInt：真正的非负或任意整数数字（拒绝布尔/字符串/浮点）。
const isStrictInt = (v) => typeof v === 'number' && Number.isFinite(v) && Number.isInteger(v)

// normalizeInt 把值归一成 [min, max] 内整数；无法解析或越界一律回退 fallback。
function normalizeInt(value, fallback, min, max) {
  const n = toInt(value, NaN)
  if (!Number.isInteger(n) || n < min || n > max) return fallback
  return n
}

// codePointLength 用码点计数（镜像 mb_strlen），避免把代理对拆开。
export function codePointLength(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// ---- 查询构造 ----

// buildCouponsQuery 把视图层筛选与分页转成 v11 查询串契约
// {status, scene, type, validity, wd, page, per_page}。仅携带已选中的筛选键；
// 非法/缺省分页回退默认值（page=1, per_page=20）。status/scene/type/validity 的
// 非法值直接丢弃（服务端 422 validation_failed 兜底），wd 空串不携带。
export function buildCouponsQuery({ page, perPage, status, scene, type, validity, wd } = {}) {
  const q = {
    page: normalizeInt(page, PAGE_DEFAULT, 1, PAGE_MAX),
    per_page: normalizeInt(perPage, PER_PAGE_DEFAULT, 1, PER_PAGE_MAX)
  }
  if (status === COUPON_STATUS.DISABLED || status === COUPON_STATUS.ENABLED) {
    q.status = status
  }
  if (scene === COUPON_SCENE.ALL || scene === COUPON_SCENE.RECHARGE || scene === COUPON_SCENE.VIP) {
    q.scene = scene
  }
  if (type === COUPON_TYPE.AMOUNT || type === COUPON_TYPE.DISCOUNT) {
    q.type = type
  }
  if (validity === COUPON_VALIDITY.ACTIVE || validity === COUPON_VALIDITY.EXPIRED) {
    q.validity = validity
  }
  if (typeof wd === 'string' && wd.trim() !== '') {
    q.wd = wd.trim()
  }
  return q
}

// ---- 响应解包 ----

// unwrapData 从请求层返回值中取出 v11 的 {items, pagination} 或单行/删除计数。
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

// normalizeTarget 白名单化 target：服务端已解码为数组/对象或 null，其它形状回退 null。
function normalizeTarget(v) {
  if (v == null) return null
  if (typeof v === 'object') return v // 数组也是 object
  return null
}

// normalizeCouponItem 白名单化单个条目，字段与类型对齐 couponDTO。
export function normalizeCouponItem(item) {
  const src = item && typeof item === 'object' ? item : {}
  return {
    id: toInt(src.id, 0),
    name: toStr(src.name),
    type: toStr(src.type),
    value: toStr(src.value),
    min_price: toStr(src.min_price),
    scene: toStr(src.scene),
    target: normalizeTarget(src.target),
    total: toInt(src.total, 0),
    received: toInt(src.received, 0),
    used: toInt(src.used, 0),
    per_user: toInt(src.per_user, 1),
    start_at: toStr(src.start_at),
    end_at: toStr(src.end_at),
    status: toInt(src.status, 0),
    created_at: toStr(src.created_at)
  }
}

// normalizeCoupons 把 v11 分页响应归一成 {items, page, perPage, total, totalPages}。
export function normalizeCoupons(data) {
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
    items: rawItems.map(normalizeCouponItem),
    page: normalizeInt(pagination.page, PAGE_DEFAULT, 1, PAGE_MAX),
    perPage,
    total,
    totalPages
  }
}

// ---- 错误分类 ----

// classifyError 把 axios 风格错误对象归一成 {kind, code, message, httpStatus}。
// kind ∈ ERROR_KIND；code 取机器码（GVA data.error 或 v11 error），缺失按 HTTP
// 状态给默认码。404 单独成类，供更新/删除的「不存在」分支交互。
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
    return { kind: ERROR_KIND.NETWORK, code: machineCode || 'network_error', message, httpStatus: status }
  }
  if (status === 401) {
    return { kind: ERROR_KIND.UNAUTHORIZED, code: machineCode || 'unauthorized', message, httpStatus: status }
  }
  if (status === 403) {
    return { kind: ERROR_KIND.FORBIDDEN, code: machineCode || 'forbidden', message, httpStatus: status }
  }
  if (status === 404) {
    return { kind: ERROR_KIND.NOT_FOUND, code: machineCode || 'not_found', message, httpStatus: status }
  }
  if (status === 422) {
    return { kind: ERROR_KIND.VALIDATION, code: machineCode || 'validation_failed', message, httpStatus: status }
  }
  if (status >= 500) {
    return { kind: ERROR_KIND.SERVER, code: machineCode || 'internal_error', message, httpStatus: status }
  }
  return { kind: ERROR_KIND.UNKNOWN, code: machineCode || 'unknown', message, httpStatus: status }
}

// deriveViewState 由加载/结果标志推导视图状态。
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

// ---- 展示辅助 ----

export function statusLabel(status) {
  return status === COUPON_STATUS.ENABLED ? '启用' : '停用'
}

export function statusTagType(status) {
  return status === COUPON_STATUS.ENABLED ? 'success' : 'info'
}

export function typeLabel(type) {
  switch (type) {
    case COUPON_TYPE.AMOUNT:
      return '满减'
    case COUPON_TYPE.DISCOUNT:
      return '折扣'
    default:
      return type || '—'
  }
}

export function sceneLabel(scene) {
  switch (scene) {
    case COUPON_SCENE.ALL:
      return '全场'
    case COUPON_SCENE.RECHARGE:
      return '充值'
    case COUPON_SCENE.VIP:
      return '会员'
    default:
      return scene || '—'
  }
}

// targetSummary 把 target 解码值渲染为可读摘要（表格列）。
export function targetSummary(target) {
  if (target == null) return '不限'
  const s = JSON.stringify(target)
  return s.length > 24 ? `${s.slice(0, 24)}…` : s
}

// ---- 写表单校验与载荷构造 ----

const DATETIME_RE = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})$/

// daysInMonth 返回某年某月的天数（含闰年），镜像 Go time 包的逐字段校验。
function daysInMonth(year, month) {
  const leap = (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0
  return [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1]
}

// isValidDatetime 严格校验 "YYYY-MM-DD HH:mm:ss"；空串视为不设限（合法）。
// 不再用 new Date()（它会宽容地把 2026-02-30 / 24:00:00 归一成下一天），而是
// 逐字段核对月/日/时/分/秒与闰年，镜像 Go nullableDatetime 的 time.Parse 行为。
export function isValidDatetime(s) {
  if (typeof s !== 'string' || s === '') return true
  const m = DATETIME_RE.exec(s)
  if (!m) return false
  const year = Number(m[1])
  const month = Number(m[2])
  const day = Number(m[3])
  const hour = Number(m[4])
  const minute = Number(m[5])
  const second = Number(m[6])
  if (month < 1 || month > 12) return false
  if (hour > 23 || minute > 59 || second > 59) return false
  if (day < 1 || day > daysInMonth(year, month)) return false
  return true
}

// isValidDecimal 校验非负小数字符串（镜像 Go parseDecimal）：接受 "0"/"0.5"/
// "0.50"/"100"/"100.00" 与前导 '+'；拒绝 ""/"-1"/"1e2"/"10."/非数字字符。
export function isValidDecimal(s) {
  if (typeof s !== 'string') return false
  let t = s
  if (t === '') return false
  if (t[0] === '+') t = t.slice(1)
  if (t === '' || t[0] === '-') return false
  let intPart = t
  let frac = ''
  const i = t.indexOf('.')
  if (i >= 0) {
    intPart = t.slice(0, i)
    frac = t.slice(i + 1)
    if (frac === '') return false
  }
  if (intPart === '') return false
  if (!/^\d+$/.test(intPart)) return false
  if (frac !== '' && !/^\d+$/.test(frac)) return false
  return true
}

// parseDecimalWhole 镜像 Go parseDecimal 的 strconv.ParseInt(intPart, 10, 64)：
// 整数部分必须是十进制数字且 ≤ int64 上限，否则返回 null（后端 validation_failed）。
// 用于 value（amount/discount）的 int64 溢出拒绝——min_price 走 validNonNegativeDecimal
// 无此上界（后端 validNonNegativeDecimal 只查形状不查 int64），故不在此处通用。
function parseDecimalWhole(intPart) {
  if (!/^\d+$/.test(intPart)) return null
  try {
    const n = BigInt(intPart)
    return n <= INT64_MAX ? n : null
  } catch {
    return null
  }
}

// decimalGreaterThanZero：小数严格 > 0（镜像 Go positiveDecimal + parseDecimal 的 int64 上界）。
export function decimalGreaterThanZero(s) {
  if (!isValidDecimal(s)) return false
  let t = s
  if (t[0] === '+') t = t.slice(1)
  const i = t.indexOf('.')
  const intPart = i >= 0 ? t.slice(0, i) : t
  const frac = i >= 0 ? t.slice(i + 1) : ''
  const whole = parseDecimalWhole(intPart)
  if (whole === null) return false
  return whole > 0n || /[1-9]/.test(frac)
}

// decimalInOpenUnit：小数位于开区间 (0, 1)（镜像 Go ratioInOpenUnit + parseDecimal 的 int64 上界）。
export function decimalInOpenUnit(s) {
  if (!isValidDecimal(s)) return false
  let t = s
  if (t[0] === '+') t = t.slice(1)
  const i = t.indexOf('.')
  const intPart = i >= 0 ? t.slice(0, i) : t
  const frac = i >= 0 ? t.slice(i + 1) : ''
  const whole = parseDecimalWhole(intPart)
  if (whole === null) return false
  return whole === 0n && /[1-9]/.test(frac)
}

// ---- target 解析（严格镜像服务端 JSON 形状与裸整数规则） ----

// extractRawArrayElements 从合法 JSON 文本中取出 `key` 对应的数组字面量的
// 顶层元素原始 token（去掉逗号/空白），正确处理嵌套与引号内的逗号/方括号。
// key 缺失或值不是数组时返回 null。对重复键取最后一次出现（镜像 Go json.Unmarshal
// 到 map 与 JS JSON.parse 的 last-wins 语义），保证「校验的值 == 提交的值」。
// 调用方已先经 JSON.parse 成功，因此输入是良构 JSON。
function extractRawArrayElements(text, key) {
  const re = new RegExp('"' + key + '"\\s*:\\s*\\[', 'g')
  let m
  let last = null
  while ((m = re.exec(text)) !== null) last = m
  if (!last) return null
  const open = last.index + last[0].length - 1 // '[' 的下标
  let depth = 0
  let inStr = false
  let start = open + 1
  const elems = []
  for (let i = open + 1; i < text.length; i++) {
    const c = text[i]
    if (inStr) {
      if (c === '\\') {
        i++
        continue
      }
      if (c === '"') inStr = false
      continue
    }
    if (c === '"') {
      inStr = true
      continue
    }
    if (c === '[' || c === '{') {
      depth++
      continue
    }
    if (c === ']' || c === '}') {
      if (c === ']' && depth === 0) {
        const raw = text.slice(start, i).trim()
        if (raw !== '') elems.push(raw)
        return elems
      }
      depth--
      continue
    }
    if (c === ',' && depth === 0) {
      elems.push(text.slice(start, i).trim())
      start = i + 1
    }
  }
  return null
}

// isBareJsonInt 镜像 Go jsonIntAtLeast：只接受「裸 JSON 整数」——纯 ASCII 数字
// 组成（无小数点/指数/正负号），值可放入 int64 且 ≥ min。因此 3.0 / 3e2 /
// "3" / true / null / 越界大数全部拒绝，只有 3 / 42 这类字面量通过。
// 额外要求提交路径（JSON.parse→JSON.stringify）无损往返：> 2^53 的裸整数在
// JS 浮点中可能被舍入（如 9223372036854775807 → 9223372036854775808），提交后
// 后端 strconv.ParseInt 必然 422，故前端须先行拒绝（P1 修复）。
function isBareJsonInt(raw, min) {
  const t = raw.trim()
  if (!/^\d+$/.test(t)) return false
  let n
  try {
    n = BigInt(t)
  } catch {
    return false
  }
  if (n > INT64_MAX || n < BigInt(min)) return false
  // 无损往返校验：JSON.parse(数字字面量) 必须还原为同一整数，否则提交必失败。
  const asNumber = Number(t)
  if (!Number.isInteger(asNumber) || BigInt(asNumber) !== n) return false
  return true
}

// parseTargetText 把 target 文本框内容解析为载荷 JSON 值，并按 scene 校验形状
// （镜像 handler.targetField + service.validateTarget）：
//   - 空串 → null（不设限）
//   - scene=vip → 对象，键 ⊆ {groups,longs}，groups 为 ≥3 的裸整数数组，longs 白名单
//   - scene=recharge → JSON 数组
//   - scene=all → null / 数组 / 对象（标量一律拒绝，镜像 targetField 的 JSON 形状门）
export function parseTargetText(scene, text) {
  const trimmed = typeof text === 'string' ? text.trim() : ''
  if (trimmed === '') return { ok: true, value: null }

  let parsed
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return { ok: false, message: '适用目标不是合法 JSON' }
  }

  // JSON null（含字面量 "null"）= 不设限，所有场景均等价于空串（镜像 targetField
  // 的 nil → "" 与 validateTarget 的 target=="" 直通）。后端对 vip/recharge 的 target:null
  // 同样放行，前端不再拒绝（P2 对齐）。
  if (parsed === null) return { ok: true, value: null }

  if (scene === COUPON_SCENE.VIP) {
    if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { ok: false, message: '会员场景的适用目标必须是 {groups,longs} 对象' }
    }
    for (const k of Object.keys(parsed)) {
      if (k !== 'groups' && k !== 'longs') {
        return { ok: false, message: `会员场景目标仅允许 groups/longs，出现非法键「${k}」` }
      }
    }
    if (parsed.groups !== undefined) {
      if (!Array.isArray(parsed.groups)) {
        return { ok: false, message: '会员场景目标 groups 必须是数组' }
      }
      // 严格裸整数校验：不能只依赖 JSON.parse 后 Number.isInteger（它会把 3.0/3e2
      // 归一成 3 放行），必须比对原始 JSON 数字字面量，同 Go jsonIntAtLeast。
      const rawElems = extractRawArrayElements(trimmed, 'groups')
      if (!rawElems) {
        return { ok: false, message: '会员场景目标 groups 解析失败' }
      }
      for (const raw of rawElems) {
        if (!isBareJsonInt(raw, MIN_TARGET_GROUP_ID)) {
          return { ok: false, message: `会员场景目标 groups 必须是 ≥${MIN_TARGET_GROUP_ID} 的整数` }
        }
      }
    }
    if (parsed.longs !== undefined) {
      if (!Array.isArray(parsed.longs)) {
        return { ok: false, message: '会员场景目标 longs 必须是数组' }
      }
      for (const d of parsed.longs) {
        if (!VIP_LONG_WHITELIST.includes(d)) {
          return { ok: false, message: `会员场景目标 longs 仅允许 ${VIP_LONG_WHITELIST.join('/')}` }
        }
      }
    }
    return { ok: true, value: parsed }
  }

  if (scene === COUPON_SCENE.RECHARGE) {
    if (!Array.isArray(parsed)) {
      return { ok: false, message: '充值场景的适用目标必须是 JSON 数组' }
    }
    return { ok: true, value: parsed }
  }

  // scene=all：targetField 只接受 null / 数组 / 对象，标量（数字/字符串/布尔）
  // 会 422。客户端同样拒绝，不能依赖后端统一 422。
  if (parsed === null || typeof parsed === 'object') {
    return { ok: true, value: parsed }
  }
  return { ok: false, message: '全场场景的适用目标只能是 null、数组或对象' }
}

// targetToText 把行数据的 target（解码值）还原为文本框 JSON 字符串。
export function targetToText(target) {
  if (target == null) return ''
  return JSON.stringify(target)
}

const validationOk = () => ({ ok: true })
const validationErr = (message) => ({ ok: false, message })

// validateCouponField 逐字段校验，返回 {ok, message}。value 依赖 type、target 依赖
// scene，因此传整个 form。
export function validateCouponField(field, value, form = {}) {
  switch (field) {
    case 'name': {
      const s = typeof value === 'string' ? value : ''
      if (s.trim() === '') return validationErr('优惠券名称不能为空')
      if (codePointLength(s.trim()) > NAME_MAX) return validationErr(`优惠券名称最多 ${NAME_MAX} 个字符`)
      return validationOk()
    }
    case 'type': {
      if (value !== COUPON_TYPE.AMOUNT && value !== COUPON_TYPE.DISCOUNT) {
        return validationErr('类型必须是 amount 或 discount')
      }
      return validationOk()
    }
    case 'value': {
      const s = typeof value === 'string' ? value.trim() : String(value ?? '')
      if (!isValidDecimal(s)) return validationErr('金额/折扣必须是合法非负小数')
      if (form.type === COUPON_TYPE.AMOUNT) {
        if (!decimalGreaterThanZero(s)) return validationErr('满减金额必须大于 0')
      } else if (form.type === COUPON_TYPE.DISCOUNT) {
        if (!decimalInOpenUnit(s)) return validationErr('折扣比例必须在 0 到 1 之间（不含 0 和 1）')
      } else {
        return validationErr('请先选择有效类型')
      }
      return validationOk()
    }
    case 'min_price': {
      const s = typeof value === 'string' ? value.trim() : String(value ?? '')
      if (s === '') return validationOk() // 空 = 服务端默认 "0.00"
      if (!isValidDecimal(s)) return validationErr('满减门槛必须是合法非负小数')
      return validationOk()
    }
    case 'scene': {
      if (
        value !== COUPON_SCENE.ALL &&
        value !== COUPON_SCENE.RECHARGE &&
        value !== COUPON_SCENE.VIP
      ) {
        return validationErr('场景必须是 all/recharge/vip')
      }
      return validationOk()
    }
    case 'target': {
      const res = parseTargetText(form.scene, value)
      return res.ok ? validationOk() : validationErr(res.message)
    }
    case 'total': {
      // 空/未设 = 服务端默认 0；否则必须是真正的整数数字 ≥0（拒绝字符串/布尔/浮点）。
      // 服务端 writeInput 的 intField 用 json.Number.Int64()，超 int64 上限 → 422（P1 修复）。
      if (value === null || value === undefined || value === '') return validationOk()
      if (!isStrictInt(value) || value < 0) return validationErr('发行总量必须是 ≥0 的整数')
      if (BigInt(value) > INT64_MAX) return validationErr('发行总量超出范围')
      return validationOk()
    }
    case 'start_at':
    case 'end_at': {
      if (!isValidDatetime(value)) return validationErr('时间格式必须为 YYYY-MM-DD HH:mm:ss')
      return validationOk()
    }
    case 'status': {
      if (value !== COUPON_STATUS.DISABLED && value !== COUPON_STATUS.ENABLED) {
        return validationErr('状态必须是 0 或 1')
      }
      return validationOk()
    }
    default:
      return validationOk()
  }
}

// buildCouponPayload 校验整个表单并构造 POST/PUT 载荷（镜像 CouponWriteValidate +
// normalizeWrite）。start_at/end_at 仅非空时携带；target 解析为 null/数组/对象；
// min_price 空 → 由服务端默认 "0.00"，此处显式填 "0.00" 保持一致。
export function buildCouponPayload(form) {
  const errors = []
  const fields = ['name', 'type', 'value', 'min_price', 'scene', 'target', 'total', 'start_at', 'end_at', 'status']
  for (const f of fields) {
    const res = validateCouponField(f, form[f], form)
    if (!res.ok) errors.push({ field: f, message: res.message })
  }
  // 跨字段：start_at < end_at（两者均设时）
  if (isPresent(form.start_at) && isPresent(form.end_at)) {
    const s = new Date(String(form.start_at).replace(' ', 'T')).getTime()
    const e = new Date(String(form.end_at).replace(' ', 'T')).getTime()
    if (!Number.isNaN(s) && !Number.isNaN(e) && s >= e) {
      errors.push({ field: 'start_at', message: '开始时间必须早于结束时间' })
    }
  }
  if (errors.length > 0) return { ok: false, errors }

  const targetRes = parseTargetText(form.scene, form.target)
  if (!targetRes.ok) return { ok: false, errors: [{ field: 'target', message: targetRes.message }] }

  const total = isPresent(form.total) ? form.total : 0

  const payload = {
    name: String(form.name).trim(),
    type: form.type,
    value: String(form.value).trim(),
    min_price: isPresent(form.min_price) ? String(form.min_price).trim() : '0.00',
    scene: form.scene,
    target: targetRes.value,
    total,
    status: form.status === COUPON_STATUS.DISABLED ? COUPON_STATUS.DISABLED : COUPON_STATUS.ENABLED
  }
  if (isPresent(form.start_at)) payload.start_at = String(form.start_at)
  if (isPresent(form.end_at)) payload.end_at = String(form.end_at)
  return { ok: true, payload }
}

// buildDeleteManyPayload 校验批量删除 ids（镜像 CouponIdsValidate：1..1000 个、
// 每个 [1, 4294967295] 正整数）。返回 {ok, ids, message}，不在此处去重（服务端去重）。
// 只接受真正的整数数字，拒绝字符串/布尔/浮点（服务端只认 JSON 整数）。
export function buildDeleteManyPayload(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, message: '请先选择要删除的优惠券' }
  }
  if (ids.length > BATCH_MAX) {
    return { ok: false, message: `一次最多删除 ${BATCH_MAX} 条` }
  }
  const out = []
  for (const id of ids) {
    if (!isStrictInt(id) || id < 1 || id > ID_MAX) {
      return { ok: false, message: `存在非法 id（需为 1..${ID_MAX} 整数）` }
    }
    out.push(id)
  }
  return { ok: true, ids: out }
}
