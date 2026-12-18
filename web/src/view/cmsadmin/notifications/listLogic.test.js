import test from 'node:test'
import assert from 'node:assert/strict'
import axios from 'axios'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PAGE_MAX,
  IS_READ_OPTIONS,
  PERMISSION_DENIED_MSG,
  notificationFilterFields,
  validateFilterValue,
  normalizeFilters,
  validateQuery,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  isReadLabel,
  broadcastLabel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const oneItem = [
  {
    id: 1,
    user_id: 0,
    type: 'announce',
    title: '系统公告',
    content: '维护通知',
    link: '',
    is_read: true,
    is_broadcast: true,
    created_at: '2026-12-18 10:00:00'
  }
]

// ---- Query-shape constants ---------------------------------------------------

test('contract constants mirror NotifyAdminListValidate', () => {
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(PAGE_MAX, 1000000000)
  assert.deepEqual(IS_READ_OPTIONS, [
    { value: 0, label: '未读' },
    { value: 1, label: '已读' }
  ])
  // Exactly the controller's array_diff_key whitelist.
  assert.deepEqual(
    notificationFilterFields.map((f) => f.key),
    ['user_id', 'type', 'is_read', 'keyword']
  )
})

test('validateQuery accepts the defaults', () => {
  const res = validateQuery({})
  assert.equal(res.ok, true)
  assert.deepEqual(res.errors, [])
})

// ---- Filter value parsing (positive and negative examples) -------------------

test('validateFilterValue parses user_id with min 0 (0 selects broadcast)', () => {
  const field = notificationFilterFields.find((f) => f.key === 'user_id')
  assert.deepEqual(validateFilterValue(field, '0'), { ok: true, value: 0 })
  assert.deepEqual(validateFilterValue(field, '42'), { ok: true, value: 42 })
  assert.deepEqual(validateFilterValue(field, ''), { ok: true, value: null })
  assert.equal(validateFilterValue(field, '-1').ok, false) // below min 0
  assert.equal(validateFilterValue(field, '01').ok, false) // leading zero
  assert.equal(validateFilterValue(field, 'x').ok, false)
})

test('validateFilterValue parses is_read as a 0/1 flag', () => {
  const field = notificationFilterFields.find((f) => f.key === 'is_read')
  assert.deepEqual(validateFilterValue(field, '0'), { ok: true, value: 0 })
  assert.deepEqual(validateFilterValue(field, '1'), { ok: true, value: 1 })
  assert.deepEqual(validateFilterValue(field, 0), { ok: true, value: 0 })
  assert.deepEqual(validateFilterValue(field, ''), { ok: true, value: null })
  assert.equal(validateFilterValue(field, '2').ok, false)
  assert.equal(validateFilterValue(field, 'true').ok, false)
})

test('validateFilterValue enforces type (<=20) and keyword (<=100) lengths', () => {
  const typeField = notificationFilterFields.find((f) => f.key === 'type')
  assert.deepEqual(validateFilterValue(typeField, ' announce '), { ok: true, value: 'announce' })
  assert.deepEqual(validateFilterValue(typeField, ''), { ok: true, value: null })
  assert.equal(validateFilterValue(typeField, 'x'.repeat(20)).ok, true)
  assert.equal(validateFilterValue(typeField, 'x'.repeat(21)).ok, false)

  const kwField = notificationFilterFields.find((f) => f.key === 'keyword')
  assert.deepEqual(validateFilterValue(kwField, ' 维护 '), { ok: true, value: '维护' })
  assert.equal(validateFilterValue(kwField, 'x'.repeat(100)).ok, true)
  assert.equal(validateFilterValue(kwField, 'x'.repeat(101)).ok, false)
})

// ---- normalizeFilters --------------------------------------------------------

test('normalizeFilters drops empty values and rejects unknown keys', () => {
  const { filters, errors } = normalizeFilters({
    user_id: '0',
    type: ' announce ',
    is_read: '',
    keyword: '',
    bogus: 1
  })
  assert.deepEqual(errors.map((e) => e.field), ['bogus'])
  assert.deepEqual(filters, { user_id: 0, type: 'announce' })
})

test('normalizeFilters keeps is_read=0 (not dropped as falsy)', () => {
  assert.deepEqual(normalizeFilters({ is_read: 0 }).filters, { is_read: 0 })
  assert.deepEqual(normalizeFilters({ is_read: 1 }).filters, { is_read: 1 })
})

// ---- validateQuery (whitelist + bounds) --------------------------------------

test('validateQuery rejects out-of-range page/per_page', () => {
  assert.equal(validateQuery({ page: '0' }).ok, false)
  assert.equal(validateQuery({ page: '-1' }).ok, false)
  assert.equal(validateQuery({ per_page: '0' }).ok, false)
  assert.equal(validateQuery({ per_page: '101' }).ok, false)
  assert.equal(validateQuery({ page: '1', per_page: '100' }).ok, true)
})

test('validateQuery enforces the v11 PAGE_MAX bound (1000000000)', () => {
  assert.equal(validateQuery({ page: '1000000000' }).ok, true)
  assert.equal(validateQuery({ page: '1000000001' }).ok, false)
})

test('validateQuery rejects unknown filter keys (422 validation_failed)', () => {
  const res = validateQuery({ evil_key: '1' })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'evil_key'))
})

test('validateQuery rejects an order/repeat param (not part of the whitelist)', () => {
  assert.equal(validateQuery({ order: 'id' }).ok, false)
  assert.equal(validateQuery({ repeat: '1' }).ok, false)
})

test('validateQuery enforces the four filter fields', () => {
  assert.equal(validateQuery({ user_id: '0' }).ok, true)
  assert.equal(validateQuery({ user_id: '-1' }).ok, false)
  assert.equal(validateQuery({ is_read: '0' }).ok, true)
  assert.equal(validateQuery({ is_read: '2' }).ok, false)
  assert.equal(validateQuery({ type: 'announce' }).ok, true)
  assert.equal(validateQuery({ type: 'x'.repeat(21) }).ok, false)
  assert.equal(validateQuery({ keyword: '维护' }).ok, true)
  assert.equal(validateQuery({ keyword: 'x'.repeat(101) }).ok, false)
})

// ---- buildQuery --------------------------------------------------------------

test('buildQuery produces the full GET query for /admin/notifications', () => {
  const { ok, query, errors } = buildQuery({
    page: 2,
    perPage: 50,
    filters: { user_id: 0, type: 'announce', is_read: 0, keyword: '维护' }
  })
  assert.equal(ok, true)
  assert.deepEqual(errors, [])
  assert.deepEqual(query, {
    page: 2,
    per_page: 50,
    user_id: 0,
    type: 'announce',
    is_read: 0,
    keyword: '维护'
  })
})

test('buildQuery omits empty filters and emits only page/per_page by default', () => {
  const { ok, query } = buildQuery()
  assert.equal(ok, true)
  assert.deepEqual(query, { page: 1, per_page: 20 })
})

test('buildQuery never emits an order/repeat key (server fixes ordering)', () => {
  const { ok, query } = buildQuery({ filters: { user_id: 0 } })
  assert.equal(ok, true)
  assert.equal('order' in query, false)
  assert.equal('repeat' in query, false)
  assert.equal(query.user_id, 0)
})

test('buildQuery returns errors instead of a query for invalid input', () => {
  const { ok, query, errors } = buildQuery({ filters: { user_id: '-1' } })
  assert.equal(ok, false)
  assert.equal(query, null)
  assert.ok(errors.length > 0)
})

test('buildQuery rejects unknown filter keys', () => {
  const { ok, errors } = buildQuery({ filters: { bogus: 1 } })
  assert.equal(ok, false)
  assert.ok(errors.some((e) => e.field === 'bogus'))
})

test('axios serializes user_id=0 and is_read=0 (never dropped)', () => {
  const q = buildQuery({ filters: { user_id: 0, is_read: 0 } }).query
  const uri = axios.getUri({ url: '/admin/notifications', params: q })
  assert.ok(uri.includes('user_id=0'), `expected user_id=0 in ${uri}`)
  assert.ok(uri.includes('is_read=0'), `expected is_read=0 in ${uri}`)
})

// ---- GVA envelope parsing ----------------------------------------------------

test('parseGvaListResponse parses the GVA success envelope', () => {
  const res = parseGvaListResponse(gvaPage(oneItem))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].title, '系统公告')
  assert.equal(res.items[0].is_broadcast, true)
  assert.deepEqual(res.pagination, { page: 1, per_page: 20, total: 1, total_pages: 1 })
})

test('parseGvaListResponse maps code===7 + 权限不足 (Casbin, HTTP 200) to forbidden', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
  assert.equal(res.httpStatus, 200)
})

test('parseGvaListResponse maps a machine-coded business error to its code', () => {
  const res = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseGvaListResponse maps a generic code===7 failure to error', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: '操作失败' }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'error')
  assert.equal(res.message, '操作失败')
})

test('parseGvaListResponse handles a raw axios response (body without code)', () => {
  const raw = { status: 200, data: { items: oneItem, pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } } }
  assert.equal(parseGvaListResponse(raw).ok, true)
  assert.equal(parseGvaListResponse({ status: 200, data: {} }).ok, false)
  assert.equal(parseGvaListResponse(null).code, 'invalid_response')
})

test('parseListData is strict: missing items/pagination are invalid, not empty success', () => {
  assert.equal(parseListData({ status: 'ok' }).ok, false) // v11 shape never treated as GVA success
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
  assert.equal(parseListData({ items: [] }).ok, false) // missing pagination
  assert.equal(parseListData(null).ok, false)
})

test('parseHttpError maps the GVA error envelope (403 forbidden with machine code)', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, '权限不足')
  assert.equal(res.httpStatus, 403)
})

test('parseHttpError maps 401 JWT (data=null) to unauthorized with server msg', () => {
  const res = parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录或非法访问，请登录' } } })
  assert.equal(res.code, 'unauthorized')
  assert.equal(res.message, '未登录或非法访问，请登录')
})

test('parseHttpError maps 422 to validation_failed via machine code', () => {
  const res = parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } } })
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseHttpError maps 403 without machine code via HTTP status', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: {}, msg: '权限不足' } } })
  assert.equal(res.code, 'forbidden')
})

test('parseHttpError maps non-GVA bodies and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 404, data: 'not found' } }).code, 'http_404')
  assert.equal(parseHttpError({ response: { status: 422, data: {} } }).code, 'validation_failed')
  assert.equal(parseHttpError({}).code, 'network')
  assert.equal(parseHttpError({}).httpStatus, 0)
})

// ---- List state machine ------------------------------------------------------

test('list model transitions loading → success with items', async () => {
  const calls = []
  const model = createListModel({
    fetchPage: async (query) => {
      calls.push(query)
      return parseGvaListResponse(gvaPage(oneItem))
    }
  })
  assert.equal(model.state.phase, 'idle')
  const p = model.load()
  assert.equal(model.state.phase, 'loading')
  await p
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)
  assert.equal(model.state.pagination.total, 1)
  assert.deepEqual(calls[0], { page: 1, per_page: 20 })
})

test('list model transitions loading → empty for zero items', async () => {
  const model = createListModel({
    fetchPage: async () =>
      parseGvaListResponse(gvaOk({ items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }))
  })
  await model.load()
  assert.equal(model.state.phase, 'empty')
  assert.equal(model.state.items.length, 0)
})

test('list model maps a GVA forbidden result to the forbidden (permission) state', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps a thrown 403 rejection to forbidden', async () => {
  const model = createListModel({
    fetchPage: async () => {
      throw { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps other failures to the error state', async () => {
  const model = createListModel({
    fetchPage: async () => { throw {} }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'network')
})

test('list model surfaces invalid query as a validation error without calling fetch', async () => {
  let called = false
  const model = createListModel({ fetchPage: async () => { called = true } })
  model.setQuery({ filters: { user_id: '-1' } })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('list model pagination keeps filters and changes page', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage(oneItem))
    }
  })
  model.setQuery({ filters: { type: 'announce' }, page: 1 })
  await model.load()
  model.setQuery({ page: 2 })
  await model.load()
  assert.equal(seen.length, 2)
  assert.equal(seen[1].page, 2)
  assert.equal(seen[1].type, 'announce')
})

// ---- Display helpers ---------------------------------------------------------

test('isReadLabel / broadcastLabel render human labels', () => {
  assert.equal(isReadLabel(true), '已读')
  assert.equal(isReadLabel(false), '未读')
  assert.equal(isReadLabel(1), '已读')
  assert.equal(isReadLabel(0), '未读')
  assert.equal(broadcastLabel(true), '广播')
  assert.equal(broadcastLabel(false), '定向')
  assert.equal(broadcastLabel(0), '定向')
})

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})
