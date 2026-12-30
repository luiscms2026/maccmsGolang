import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PAGE_MAX,
  CODE_MAX_LEN,
  PAY_TYPE_MAX_LEN,
  STATUS_LABELS,
  STATUS_FILTER_OPTIONS,
  PAY_TYPE_LABELS,
  PAY_TYPE_OPTIONS,
  STATUS_PENDING,
  STATUS_PAID,
  STATUS_CANCELED,
  runeCount,
  formatPrice,
  statusLabel,
  payTypeLabel,
  normalizeRow,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseGvaMutationResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle,
  MAX_DELETE_IDS,
  validateDeleteIds
} from './listLogic.js'

// Synthetic only — the envelopes mirror the v11 GET /admin/orders output
// (PaymentAdminService::adminListOrders + ApiResponse::paginated), not any
// real order data.

const row = (overrides = {}) => ({
  id: 1,
  user_id: 7,
  code: 'PAY20261217123456123456',
  price: 10,
  points: 1000,
  pay_type: 'alipay',
  status: STATUS_PENDING,
  paid_at: null,
  created_at: '2026-12-17 10:00:00',
  user_name: '测试会员',
  ...overrides
})

const listEnvelope = (items, pagination) => ({
  code: 0,
  data: { items, pagination },
  msg: '成功'
})

const pagination = (overrides = {}) => ({
  page: 1,
  per_page: 20,
  total: 1,
  total_pages: 1,
  ...overrides
})

// ---- constants --------------------------------------------------------------

test('STATUS_LABELS carries the payment_order.status mapping', () => {
  assert.deepEqual(STATUS_LABELS, { 0: '待支付', 1: '已支付', 2: '已取消' })
})

test('STATUS_FILTER_OPTIONS exposes every status as a numeric value', () => {
  assert.equal(STATUS_FILTER_OPTIONS.length, Object.keys(STATUS_LABELS).length)
  for (const opt of STATUS_FILTER_OPTIONS) {
    assert.equal(typeof opt.value, 'number')
    assert.equal(opt.label, STATUS_LABELS[opt.value])
  }
})

test('PAY_TYPE_LABELS carries the six v11 payment channel keys', () => {
  assert.deepEqual(PAY_TYPE_LABELS, {
    alipay: '支付宝',
    weixin: '微信',
    codepay: '码支付',
    epay: '易支付',
    jeepay: 'PGpay',
    zhapay: '幻兮支付'
  })
})

test('PAY_TYPE_OPTIONS exposes every channel as a string value', () => {
  assert.equal(PAY_TYPE_OPTIONS.length, Object.keys(PAY_TYPE_LABELS).length)
  for (const opt of PAY_TYPE_OPTIONS) {
    assert.equal(typeof opt.value, 'string')
    assert.equal(opt.label, PAY_TYPE_LABELS[opt.value])
  }
})

// ---- runeCount --------------------------------------------------------------

test('runeCount counts Unicode code points, not UTF-16 code units', () => {
  assert.equal(runeCount('abc'), 3)
  assert.equal(runeCount(''), 0)
  assert.equal(runeCount('你好'), 2)
  assert.equal(runeCount('🎬'), 1)
  assert.equal(runeCount(null), 0)
})

// ---- formatPrice / statusLabel / payTypeLabel ---------------------------------

test('formatPrice normalizes int/float/string amounts to two decimals', () => {
  assert.equal(formatPrice(10), '10.00')
  assert.equal(formatPrice(10.5), '10.50')
  assert.equal(formatPrice('10'), '10.00')
  assert.equal(formatPrice('10.50'), '10.50')
  assert.equal(formatPrice(0), '0.00')
  assert.equal(formatPrice(null), '-')
  assert.equal(formatPrice(undefined), '-')
  assert.equal(formatPrice(''), '-')
  assert.equal(formatPrice('abc'), 'abc')
})

test('statusLabel maps 0/1/2 and unknown to Chinese', () => {
  assert.equal(statusLabel(0), '待支付')
  assert.equal(statusLabel(1), '已支付')
  assert.equal(statusLabel(2), '已取消')
  assert.equal(statusLabel('1'), '已支付')
  assert.equal(statusLabel(3), '未知')
  assert.equal(statusLabel(null), '未知')
  assert.equal(statusLabel(undefined), '未知')
})

test('payTypeLabel maps known channels and shows unknown/empty as-is', () => {
  assert.equal(payTypeLabel('alipay'), '支付宝')
  assert.equal(payTypeLabel('zhapay'), '幻兮支付')
  assert.equal(payTypeLabel('unknown_channel'), 'unknown_channel')
  assert.equal(payTypeLabel(''), '-')
  assert.equal(payTypeLabel(null), '-')
})

// ---- normalizeRow -------------------------------------------------------------

test('normalizeRow whitelists the ten DTO fields and never invents fields', () => {
  const out = normalizeRow(
    row({ id: 9, user_id: 42, code: 'PAY1', price: '10.50', points: 1050, pay_type: 'weixin', status: STATUS_PAID, paid_at: '2026-12-17 10:00:01', created_at: '2026-12-17 09:00:00', user_name: 'nick', secret: 'leak' })
  )
  assert.deepEqual(out, {
    id: 9,
    userId: 42,
    code: 'PAY1',
    price: '10.50',
    priceText: '10.50',
    points: 1050,
    payType: 'weixin',
    payTypeLabel: '微信',
    status: STATUS_PAID,
    statusLabel: '已支付',
    paidAt: '2026-12-17 10:00:01',
    createdAt: '2026-12-17 09:00:00',
    userName: 'nick'
  })
  assert.ok(!('secret' in out))
  assert.ok(!('user_id' in out))
  assert.ok(!('pay_type' in out))
  assert.ok(!('created_at' in out))
})

test('normalizeRow maps null timestamps and missing fields to safe defaults', () => {
  const out = normalizeRow(row({ paid_at: null, created_at: null, user_name: null, price: null }))
  assert.equal(out.paidAt, '')
  assert.equal(out.createdAt, '')
  assert.equal(out.userName, '')
  assert.equal(out.priceText, '-')
  const minimal = normalizeRow(row({ code: null, pay_type: null }))
  assert.equal(minimal.code, '')
  assert.equal(minimal.payType, '')
  assert.equal(minimal.payTypeLabel, '-')
})

test('normalizeRow drops non-object rows', () => {
  assert.equal(normalizeRow(null), null)
  assert.equal(normalizeRow('x'), null)
  assert.equal(normalizeRow(42), null)
})

// ---- buildQuery ----------------------------------------------------------------

test('buildQuery defaults page/per_page and omits empty filters', () => {
  assert.deepEqual(buildQuery(), { ok: true, query: { page: 1, per_page: 20 }, errors: [] })
  assert.deepEqual(
    buildQuery({ status: null, payType: '  ', userId: null, code: ' ', startDate: '', endDate: '' }),
    { ok: true, query: { page: 1, per_page: 20 }, errors: [] }
  )
})

test('buildQuery emits the whitelisted filters and keeps status=0 distinct', () => {
  assert.deepEqual(
    buildQuery({ page: 3, perPage: 50, status: STATUS_PENDING, payType: 'alipay', userId: 7, code: 'PAY', startDate: '2026-12-01', endDate: '2026-12-17' }),
    {
      ok: true,
      query: {
        page: 3,
        per_page: 50,
        status: 0,
        pay_type: 'alipay',
        user_id: 7,
        code: 'PAY',
        start_date: '2026-12-01',
        end_date: '2026-12-17'
      },
      errors: []
    }
  )
  // status=0 must survive (it is a real filter, not "no filter")
  assert.equal(buildQuery({ status: 0 }).query.status, 0)
  assert.equal(buildQuery({ status: '1' }).query.status, 1)
})

test('buildQuery accepts string user_id/code and trims them', () => {
  const out = buildQuery({ userId: '7', code: '  PAY2026 ' })
  assert.equal(out.ok, true)
  assert.equal(out.query.user_id, 7)
  assert.equal(out.query.code, 'PAY2026')
})

test('buildQuery rejects invalid pagination', () => {
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ page: PAGE_MAX + 1 }).ok, false)
  assert.equal(buildQuery({ page: 'x' }).ok, false)
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: MAX_PER_PAGE + 1 }).ok, false)
  assert.equal(buildQuery({ perPage: 'abc' }).ok, false)
})

test('buildQuery rejects an out-of-range status', () => {
  assert.equal(buildQuery({ status: 3 }).ok, false)
  assert.equal(buildQuery({ status: -1 }).ok, false)
  assert.equal(buildQuery({ status: 'on' }).ok, false)
})

test('buildQuery rejects a non-positive or non-integer user_id', () => {
  assert.equal(buildQuery({ userId: 0 }).ok, false)
  assert.equal(buildQuery({ userId: -1 }).ok, false)
  assert.equal(buildQuery({ userId: 1.5 }).ok, false)
  assert.equal(buildQuery({ userId: 'abc' }).ok, false)
})

test('buildQuery enforces code/pay_type length bounds', () => {
  assert.equal(buildQuery({ code: 'a'.repeat(CODE_MAX_LEN) }).ok, true)
  assert.equal(buildQuery({ code: 'a'.repeat(CODE_MAX_LEN + 1) }).ok, false)
  assert.equal(buildQuery({ payType: 'a'.repeat(PAY_TYPE_MAX_LEN) }).ok, true)
  assert.equal(buildQuery({ payType: 'a'.repeat(PAY_TYPE_MAX_LEN + 1) }).ok, false)
})

test('buildQuery requires start_date/end_date to appear together', () => {
  assert.equal(buildQuery({ startDate: '2026-12-01' }).ok, false)
  assert.equal(buildQuery({ endDate: '2026-12-17' }).ok, false)
  assert.equal(buildQuery({ startDate: '2026-12-01', endDate: '' }).ok, false)
})

test('buildQuery rejects a malformed or reversed date range', () => {
  assert.equal(buildQuery({ startDate: '2026-13-40', endDate: '2026-12-17' }).ok, false)
  assert.equal(buildQuery({ startDate: '2026-12-17', endDate: '2026-12-01' }).ok, false)
  assert.equal(buildQuery({ startDate: 'not-a-date', endDate: '2026-12-17' }).ok, false)
  // an equal start/end date is valid (single-day range)
  assert.equal(buildQuery({ startDate: '2026-12-17', endDate: '2026-12-17' }).ok, true)
})

// ---- response parsing ---------------------------------------------------------

test('parseListData maps items + pagination and drops malformed rows', () => {
  const data = {
    items: [row(), row({ id: 2, status: STATUS_CANCELED, paid_at: '2026-12-17 11:00:00' }), null, 'junk'],
    pagination: pagination({ total: 2, total_pages: 1 })
  }
  const out = parseListData(data)
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].id, 1)
  assert.equal(out.items[1].statusLabel, '已取消')
  assert.equal(out.items[1].paidAt, '2026-12-17 11:00:00')
  assert.deepEqual(out.pagination, { page: 1, per_page: 20, total: 2, total_pages: 1 })
})

test('parseListData rejects missing items/pagination as invalid_response', () => {
  assert.equal(parseListData({}).ok, false)
  assert.equal(parseListData(null).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
  assert.equal(parseListData({ items: [], pagination: null }).ok, false)
  assert.deepEqual(parseListData({ items: [], pagination: {} }), {
    ok: true,
    items: [],
    pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 }
  })
})

test('parseGvaListResponse maps a success envelope and a business error envelope', () => {
  const ok = parseGvaListResponse(listEnvelope([row()], pagination({ total: 1 })))
  assert.equal(ok.ok, true)
  assert.equal(ok.items.length, 1)
  assert.equal(ok.pagination.total, 1)

  const denied = parseGvaListResponse({ code: 7, data: {}, msg: '权限不足' })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')

  const err = parseGvaListResponse({ code: 7, data: { error: 'forbidden' }, msg: '权限不足' })
  assert.equal(err.ok, false)
  assert.equal(err.code, 'forbidden')
})

test('parseHttpError maps axios rejections by status and machine code', () => {
  const forbidden = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  assert.equal(forbidden.ok, false)
  assert.equal(forbidden.code, 'forbidden')
  assert.equal(forbidden.httpStatus, 403)

  const unauthorized = parseHttpError({ response: { status: 401, data: null } })
  assert.equal(unauthorized.code, 'unauthorized')

  const validation = parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } } })
  assert.equal(validation.code, 'validation_failed')

  const network = parseHttpError({ message: 'ECONNREFUSED' })
  assert.equal(network.code, 'network')
  assert.equal(network.httpStatus, 0)
})

// ---- list state machine --------------------------------------------------------

test('createListModel.load maps a success page to the success phase', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse(listEnvelope([row()], pagination({ total: 1 })))
  })
  await model.load()
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)
  assert.equal(model.state.pagination.total, 1)
})

test('createListModel.load maps an empty page to the empty phase', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse(listEnvelope([], pagination({ total: 0 })))
  })
  await model.load()
  assert.equal(model.state.phase, 'empty')
  assert.deepEqual(model.state.items, [])
})

test('createListModel.load maps a 403 to the forbidden phase and 500 to error', async () => {
  const forbidden = createListModel({
    fetchPage: async () => ({ ok: false, code: 'forbidden', message: '权限不足', httpStatus: 403 })
  })
  await forbidden.load()
  assert.equal(forbidden.state.phase, 'forbidden')

  const error = createListModel({
    fetchPage: async () => ({ ok: false, code: 'internal_error', message: '内部错误', httpStatus: 500 })
  })
  await error.load()
  assert.equal(error.state.phase, 'error')
})

test('createListModel.load rejects transport errors into the error phase', async () => {
  const model = createListModel({
    fetchPage: async () => {
      throw { response: { status: 500, data: { code: 7, data: { error: 'internal_error' }, msg: '内部错误' } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'internal_error')
})

test('createListModel.load surfaces a client-side query error before fetching', async () => {
  let called = false
  const model = createListModel({
    fetchPage: async () => {
      called = true
      return { ok: true, items: [], pagination: pagination() }
    },
    state: {
      phase: 'idle',
      items: [],
      pagination: pagination(),
      error: null,
      query: {
        page: DEFAULT_PAGE,
        perPage: DEFAULT_PER_PAGE,
        status: null,
        payType: '',
        userId: 0, // invalid: user_id must be > 0
        code: '',
        startDate: '',
        endDate: ''
      }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('createListModel.load builds the query and forwards it to fetchPage', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (query) => {
      seen.push(query)
      return parseGvaListResponse(listEnvelope([row()], pagination({ total: 1 })))
    }
  })
  model.setQuery({ status: STATUS_PAID, code: 'PAY' })
  await model.load()
  assert.equal(seen.length, 1)
  assert.deepEqual(seen[0], { page: 1, per_page: 20, status: 1, code: 'PAY' })
  assert.equal(model.state.phase, 'success')
})

test('createListModel.setQuery merges and preserves other query keys', () => {
  const model = createListModel({ fetchPage: async () => ({ ok: true, items: [], pagination: pagination() }) })
  model.setQuery({ status: STATUS_PAID, payType: 'weixin' })
  model.setQuery({ page: 3 })
  assert.deepEqual(model.state.query, {
    page: 3,
    perPage: DEFAULT_PER_PAGE,
    status: STATUS_PAID,
    payType: 'weixin',
    userId: null,
    code: '',
    startDate: '',
    endDate: ''
  })
})

// ---- display helpers -----------------------------------------------------------

test('formatErrorTitle falls back for missing messages', () => {
  assert.equal(formatErrorTitle({ message: '内部错误' }), '内部错误')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({}), '加载失败')
})

// ---- delete helpers -----------------------------------------------------------

test('validateDeleteIds validates and dedupes the ids list', () => {
  assert.equal(validateDeleteIds([1, 2, 3]).ok, true)
  assert.deepEqual(validateDeleteIds([1, 2, 2, 3]).ids, [1, 2, 3])
  assert.equal(validateDeleteIds([]).ok, false)
  assert.equal(validateDeleteIds([0]).ok, false)
  assert.equal(validateDeleteIds([1.5]).ok, false)
  assert.equal(validateDeleteIds(Array.from({ length: MAX_DELETE_IDS + 1 }, (_, i) => i + 1)).ok, false)
})

test('parseGvaMutationResponse parses the delete envelope', () => {
  const ok = parseGvaMutationResponse({ code: 0, data: { deleted: 3 }, msg: '成功' })
  assert.equal(ok.ok, true)
  assert.equal(ok.data.deleted, 3)

  const denied = parseGvaMutationResponse({ code: 7, data: {}, msg: '权限不足' })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
})
