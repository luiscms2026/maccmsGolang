// CMS admin recharge-order list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/orders` (v11 `app/admin/controller/
// Order.php::index()` + `PaymentAdminService::adminListOrders`, trace V38925,
// 09-trade.md A8). The endpoint is read-only (order.read), accepts only the
// eight whitelisted query keys `status`/`pay_type`/`user_id`/`code`/
// `start_date`/`end_date`/`page`/`per_page` (any other key is 422
// `validation_failed` via `array_diff_key`), and returns the v11
// `ApiResponse::paginated` payload:
// `{items: [...], pagination: {page, per_page, total, total_pages}}`.
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose
// envelope is `{code, data, msg}` (code===0 success, code===7 error) — the
// v11 shared `{status,error,message,trace_id}` envelope is the *frontend*
// /public-API shape and must NOT be mixed in here.
//
// Everything is injectable and pure data so the list can be driven and tested
// with node:test without the network, a real store or Element Plus. No order
// data is fabricated anywhere in this module.

// ---- Pagination contract (app/common/validate/Pagination.php) ---------------

export const PAGE_MAX = 1000000000
export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100

// v11 AdminOrdersListValidate bounds (app/common/validate/
// AdminOrdersListValidate.php): code ≤ 30, pay_type ≤ 20, date keys ≤ 32.
export const CODE_MAX_LEN = 30
export const PAY_TYPE_MAX_LEN = 20
export const DATE_MAX_LEN = 32

// payment_order.status semantics (09-trade.md C): 0 待支付 / 1 已支付 /
// 2 已取消(预留).
export const STATUS_PENDING = 0
export const STATUS_PAID = 1
export const STATUS_CANCELED = 2

export const STATUS_LABELS = Object.freeze({
  0: '待支付',
  1: '已支付',
  2: '已取消'
})

// Filter options for the status selector: clear (no filter) is the empty
// state; 0/1/2 are real stored values.
export const STATUS_FILTER_OPTIONS = Object.freeze(
  Object.entries(STATUS_LABELS).map(([value, label]) => ({
    value: Number(value),
    label
  }))
)

// The 6 payment channel keys, in v11 PaymentDriverRegistry order
// (app/common/service/trade/PaymentDriverRegistry.php). pay_type is a plain
// string column (max 20) with no enum constraint, so an unknown value is
// shown as-is instead of being silently relabelled.
export const PAY_TYPE_LABELS = Object.freeze({
  alipay: '支付宝',
  weixin: '微信',
  codepay: '码支付',
  epay: '易支付',
  jeepay: 'PGpay',
  zhapay: '幻兮支付'
})

export const PAY_TYPE_OPTIONS = Object.freeze(
  Object.entries(PAY_TYPE_LABELS).map(([value, label]) => ({ value, label }))
)

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go) and
// the coarse-point denial text (server/api/v1/cmsadmin/*.go writeError). A
// code===7 response on HTTP 200 with this message and no machine code is a
// permission denial (missing order.read), not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers -------------------------------------------------------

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

// runeCount counts Unicode code points (matching Go utf8.RuneCountInString),
// so a code/pay_type full of CJK characters is counted by code point, not by
// UTF-16 surrogate pairs.
export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// toPositiveInt returns v as a positive integer, or null when it is not one.
function toPositiveInt(v) {
  if (isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

// toStatus maps the status filter input to 0/1/2, null (no filter), or
// undefined (invalid). 0 is a real value, distinct from null.
function toStatus(v) {
  if (v === null || v === undefined || v === '') return null
  if (isInteger(v) && (v === 0 || v === 1 || v === 2)) return v
  if (typeof v === 'string' && (v === '0' || v === '1' || v === '2')) return Number(v)
  return undefined
}

// toUserId maps the user_id filter input to a positive integer, null (no
// filter), or undefined (invalid).
function toUserId(v) {
  if (v === null || v === undefined || v === '') return null
  if (isInteger(v)) return v > 0 ? v : undefined
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : undefined
  }
  return undefined
}

// toDateValue parses a strict YYYY-MM-DD string into a Date (UTC midnight),
// or returns null when it is not a real calendar date. The page's date picker
// emits value-format="YYYY-MM-DD", so this guards against hand-edited/other
// input reaching the wire.
function toDateValue(s) {
  if (typeof s !== 'string') return null
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s.trim())
  if (!m) return null
  const y = Number(m[1])
  const mo = Number(m[2])
  const d = Number(m[3])
  const dt = new Date(Date.UTC(y, mo - 1, d))
  if (
    dt.getUTCFullYear() !== y ||
    dt.getUTCMonth() !== mo - 1 ||
    dt.getUTCDate() !== d
  ) {
    return null
  }
  return dt
}

// ---- Query building -----------------------------------------------------------

// buildQuery validates page/per_page/status/pay_type/user_id/code and the
// start_date/end_date pair against the v11 contract and returns the wire
// shape. It only emits the eight whitelisted keys; a stray key can never be
// sent. status/pay_type/user_id/code are omitted when unset, so "no filter"
// and "status=0 (待支付)" stay distinct. start_date/end_date must both be
// present or both absent, and end_date must not precede start_date (the v11
// PaymentAdminService::assertDateRange rule).
//
// Returns { ok: true, query: {page, per_page, ...}, errors: [] } or
//         { ok: false, query: null, errors: [{field, message}] }.
export function buildQuery({
  page = DEFAULT_PAGE,
  perPage = DEFAULT_PER_PAGE,
  status = null,
  payType = '',
  userId = null,
  code = '',
  startDate = '',
  endDate = ''
} = {}) {
  const errors = []

  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) {
    errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  }

  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) {
    errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })
  }

  const query = { page: p, per_page: pp }

  const s = toStatus(status)
  if (s === undefined) {
    errors.push({ field: 'status', message: 'status 只能是 0、1 或 2' })
  } else if (s !== null) {
    query.status = s
  }

  const pt = typeof payType === 'string' ? payType.trim() : ''
  if (pt !== '') {
    if (runeCount(pt) > PAY_TYPE_MAX_LEN) {
      errors.push({ field: 'pay_type', message: `pay_type 不能超过 ${PAY_TYPE_MAX_LEN} 个字符` })
    } else {
      query.pay_type = pt
    }
  }

  const uid = toUserId(userId)
  if (uid === undefined) {
    errors.push({ field: 'user_id', message: 'user_id 必须是大于 0 的整数' })
  } else if (uid !== null) {
    query.user_id = uid
  }

  const cd = typeof code === 'string' ? code.trim() : ''
  if (cd !== '') {
    if (runeCount(cd) > CODE_MAX_LEN) {
      errors.push({ field: 'code', message: `code 不能超过 ${CODE_MAX_LEN} 个字符` })
    } else {
      query.code = cd
    }
  }

  const start = typeof startDate === 'string' ? startDate.trim() : ''
  const end = typeof endDate === 'string' ? endDate.trim() : ''
  const hasStart = start !== ''
  const hasEnd = end !== ''
  if (hasStart !== hasEnd) {
    errors.push({ field: 'date_range', message: 'start_date 与 end_date 必须同时提供或同时缺省' })
  } else if (hasStart) {
    const startVal = toDateValue(start)
    const endVal = toDateValue(end)
    if (startVal === null || endVal === null) {
      errors.push({ field: 'date_range', message: 'start_date/end_date 必须是合法的 YYYY-MM-DD 日期' })
    } else if (endVal.getTime() < startVal.getTime()) {
      errors.push({ field: 'date_range', message: 'end_date 不能早于 start_date' })
    } else {
      if (start.length > DATE_MAX_LEN || end.length > DATE_MAX_LEN) {
        errors.push({ field: 'date_range', message: `日期长度不能超过 ${DATE_MAX_LEN}` })
      } else {
        query.start_date = start
        query.end_date = end
      }
    }
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// ---- Row normalization ---------------------------------------------------------

// formatPrice renders the price column (decimal(12,2), v11
// YuanAmount::normalize) as a fixed two-decimal string. Whole-yuan values
// from v11 arrive as int (10), decimal values as float (10.5); the Go slice
// stores "10.00". Any of those forms normalize to "10.00"/"10.50".
export function formatPrice(v) {
  if (v === null || v === undefined || v === '') return '-'
  const n = typeof v === 'number' ? v : Number(v)
  if (!Number.isFinite(n)) return asString(v)
  return n.toFixed(2)
}

// statusLabel maps payment_order.status to display text; unknown values are
// shown as 未知 so a future status is never mislabelled.
export function statusLabel(status) {
  if (status === null || status === undefined || status === '') return '未知'
  const n = Number(status)
  if (!Number.isInteger(n)) return '未知'
  const label = STATUS_LABELS[n]
  return label !== undefined ? label : '未知'
}

// payTypeLabel maps a known channel key to its Chinese label; unknown or empty
// values are shown as-is (or '-').
export function payTypeLabel(payType) {
  const s = asString(payType)
  if (s === '') return '-'
  return PAY_TYPE_LABELS[s] !== undefined ? PAY_TYPE_LABELS[s] : s
}

// normalizeRow maps one server order row ({id, user_id, code, price, points,
// pay_type, status, paid_at, created_at, user_name}) to typed view fields with
// safe defaults, so a missing/null field can never crash the table renderer,
// and unknown columns are never surfaced. Returns null for a non-object row.
export function normalizeRow(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    userId: asInt(row.user_id),
    code: asString(row.code),
    price: row.price,
    priceText: formatPrice(row.price),
    points: asInt(row.points),
    payType: asString(row.pay_type),
    payTypeLabel: payTypeLabel(row.pay_type),
    status: asInt(row.status),
    statusLabel: statusLabel(row.status),
    paidAt:
      row.paid_at === null || row.paid_at === undefined ? '' : asString(row.paid_at),
    createdAt:
      row.created_at === null || row.created_at === undefined
        ? ''
        : asString(row.created_at),
    userName: asString(row.user_name)
  }
}

// ---- Response envelope (GVA management envelope) -------------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`
// (e.g. `{code:7, data:{error:"forbidden"}, msg}`). `data` may be null (JWT
// 401) or an empty object (Casbin denial), in which case there is no code.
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

// parseListData parses the GVA list `data` payload — {items, pagination} —
// strictly. Missing/non-array items or missing pagination are
// invalid_response, never silently degraded to an empty success list.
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
  const items = data.items.map(normalizeRow).filter((row) => row !== null)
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

// parseGvaListResponse parses whatever the shared request layer resolves to for
// a 2xx response:
//   - {code:0, data:{items,pagination}, msg} → success list
//   - {code:7, data:{error}, msg}             → business error (HTTP 200)
//   - a raw axios `response` (body had no numeric `code`) → parsed defensively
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

// parseHttpError maps an axios-style rejection to the same normalized shape.
export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message =
      typeof data.msg === 'string' && data.msg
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

// ---- List state machine (injectable fetch, testable without Vue) --------------

// createListModel drives the loading / empty / error / forbidden states of the
// page. `fetchPage` is injected: it receives the built query object and must
// resolve to the normalized result of parseGvaListResponse/parseHttpError.
// `state` may be supplied by the caller (e.g. a Vue `reactive` object) so the
// model mutates the same object the template observes; otherwise a plain
// object is created (used by the tests).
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
        status: null,
        payType: '',
        userId: null,
        code: '',
        startDate: '',
        endDate: ''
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

// ---- Display helpers -----------------------------------------------------------

// formatErrorTitle composes the alert title shown in the error state.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}

// ---- Delete (batch) helpers -----------------------------------------------------

// MAX_DELETE_IDS is v11 BatchDeleteTarget::MAX_IDS.
export const MAX_DELETE_IDS = 1000

// validateDeleteIds validates the selected order ids against
// BatchDeleteTarget::parse (1..1000 strict positive integers, duplicates
// collapsed). Returns { ok, ids, errors }.
export function validateDeleteIds(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: '请选择要删除的订单' }] }
  }
  if (ids.length > MAX_DELETE_IDS) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: `ids 不能超过 ${MAX_DELETE_IDS} 条` }] }
  }
  const clean = []
  const seen = new Set()
  for (const v of ids) {
    const n = Number(v)
    if (!Number.isSafeInteger(n) || n <= 0) {
      return { ok: false, ids: [], errors: [{ field: 'ids', message: 'ids 必须是正整数' }] }
    }
    if (!seen.has(n)) {
      seen.add(n)
      clean.push(n)
    }
  }
  return { ok: true, ids: clean, errors: [] }
}

// parseGvaMutationResponse parses a non-list GVA envelope ({deleted:n}) for the
// delete path.
export function parseGvaMutationResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code === 0) {
    return { ok: true, data: envelope.data }
  }
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}
