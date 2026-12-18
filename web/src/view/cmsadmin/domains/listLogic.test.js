import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_MAX,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  STATUS_ENABLED,
  STATUS_DISABLED,
  BIND_TYPE_SITE,
  BIND_TYPE_MOBILE,
  BIND_TYPE_TYPE,
  BIND_TYPE_TOPIC,
  BIND_TYPES,
  PERMISSION_DENIED_MSG,
  DOMAIN_FIELDS,
  normalizeDomain,
  bindTypeLabel,
  statusLabel,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/domains
// output (server/api/v1/cmsadmin/sites/domains.go List → domainDTO), not any
// real domain data.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const row = (overrides = {}) => ({
  id: 1,
  domain: 'main.example.com',
  bind_type: BIND_TYPE_SITE,
  bind_id: null,
  status: STATUS_ENABLED,
  sort: 0,
  ...overrides
})

// ---- contract constants ------------------------------------------------------

test('contract constants mirror the v11 pagination and row shape', () => {
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.deepEqual(BIND_TYPES, ['site', 'mobile', 'type', 'topic'])
  assert.deepEqual(DOMAIN_FIELDS, [
    'id',
    'domain',
    'bind_type',
    'bind_id',
    'status',
    'sort'
  ])
})

// ---- row normalization -------------------------------------------------------

test('normalizeDomain whitelists the 6 domain fields and never invents columns', () => {
  const out = normalizeDomain(
    row({ id: 7, bind_id: 12, created_at: '2026-01-01', secret: 'x', status: STATUS_DISABLED })
  )
  assert.deepEqual(out, {
    id: 7,
    domain: 'main.example.com',
    bind_type: 'site',
    bindTypeLabel: '站点',
    bind_id: 12,
    status: 0,
    statusLabel: '禁用',
    sort: 0
  })
  assert.ok(!('created_at' in out))
  assert.ok(!('secret' in out))
})

test('normalizeDomain keeps a null bind_id as null (site/mobile without bound site)', () => {
  const out = normalizeDomain(row({ bind_type: BIND_TYPE_SITE, bind_id: null }))
  assert.equal(out.bind_id, null)
  assert.equal(out.bindTypeLabel, '站点')
})

test('normalizeDomain returns null for a non-object row', () => {
  assert.equal(normalizeDomain(null), null)
  assert.equal(normalizeDomain('x'), null)
  assert.equal(normalizeDomain(undefined), null)
})

test('normalizeDomain applies safe defaults for missing/null fields', () => {
  const out = normalizeDomain({ id: 1 })
  assert.equal(out.domain, '')
  assert.equal(out.bind_type, '')
  assert.equal(out.bindTypeLabel, '未知')
  assert.equal(out.bind_id, null)
  assert.equal(out.status, 0)
  assert.equal(out.statusLabel, '禁用')
  assert.equal(out.sort, 0)
})

test('bindTypeLabel maps the four enum values and unknown to 未知', () => {
  assert.equal(bindTypeLabel(BIND_TYPE_SITE), '站点')
  assert.equal(bindTypeLabel(BIND_TYPE_MOBILE), '移动')
  assert.equal(bindTypeLabel(BIND_TYPE_TYPE), '分类')
  assert.equal(bindTypeLabel(BIND_TYPE_TOPIC), '专题')
  assert.equal(bindTypeLabel('bogus'), '未知')
  assert.equal(bindTypeLabel(undefined), '未知')
})

test('statusLabel maps 1/0 to 正常/禁用 and unknown to 未知', () => {
  assert.equal(statusLabel(1), '正常')
  assert.equal(statusLabel('1'), '正常')
  assert.equal(statusLabel(0), '禁用')
  assert.equal(statusLabel('0'), '禁用')
  assert.equal(statusLabel(2), '未知')
  assert.equal(statusLabel(undefined), '未知')
})

// ---- query building (positive examples) --------------------------------------

test('buildQuery applies the 1/20 defaults', () => {
  assert.deepEqual(buildQuery(), { ok: true, query: { page: 1, per_page: 20 }, errors: [] })
})

test('buildQuery accepts valid page/per_page bounds', () => {
  assert.deepEqual(buildQuery({ page: 2, perPage: 50 }), {
    ok: true,
    query: { page: 2, per_page: 50 },
    errors: []
  })
  // page 上界 1e9、per_page 上界 100 均在契约内。
  assert.equal(buildQuery({ page: PAGE_MAX, perPage: MAX_PER_PAGE }).ok, true)
  assert.equal(buildQuery({ page: 1, perPage: 1 }).ok, true)
})

test('buildQuery accepts digit-only strings for robustness', () => {
  assert.deepEqual(buildQuery({ page: '3', perPage: '30' }), {
    ok: true,
    query: { page: 3, per_page: 30 },
    errors: []
  })
})

// ---- query building (negative examples) --------------------------------------

test('buildQuery rejects out-of-range and non-integer page', () => {
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ page: -1 }).ok, false)
  assert.equal(buildQuery({ page: PAGE_MAX + 1 }).ok, false)
  assert.equal(buildQuery({ page: 1.5 }).ok, false)
  assert.equal(buildQuery({ page: '2.5' }).ok, false)
  assert.equal(buildQuery({ page: '01' }).ok, false) // leading zero
  assert.equal(buildQuery({ page: null }).ok, false)
})

test('buildQuery rejects out-of-range and non-integer per_page', () => {
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: 101 }).ok, false)
  assert.equal(buildQuery({ perPage: -1 }).ok, false)
  assert.equal(buildQuery({ perPage: 1.5 }).ok, false)
  assert.equal(buildQuery({ perPage: 'abc' }).ok, false)
})

test('buildQuery only ever emits the whitelisted keys page/per_page', () => {
  const { ok, query } = buildQuery({ page: 2, perPage: 30 })
  assert.equal(ok, true)
  assert.deepEqual(Object.keys(query).sort(), ['page', 'per_page'])
  assert.ok(!('evil_key' in query))
})

// ---- GVA envelope parsing ----------------------------------------------------

test('parseGvaListResponse parses the GVA success envelope', () => {
  const res = parseGvaListResponse(gvaPage([row()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].domain, 'main.example.com')
  assert.equal(res.items[0].bindTypeLabel, '站点')
  assert.equal(res.items[0].statusLabel, '正常')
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
})

test('parseGvaListResponse handles a raw axios response (body without code)', () => {
  const raw = { status: 200, data: { items: [row()], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } } }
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

test('parseListData drops malformed rows but keeps the page', () => {
  const res = parseListData({ items: [row(), null, 'bad'], pagination: { total: 1 } })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].domain, 'main.example.com')
})

// ---- HTTP error mapping ------------------------------------------------------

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
      return parseGvaListResponse(gvaPage([row()]))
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
  model.setQuery({ page: 0 })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('list model pagination changes page and keeps per_page', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage([row()]))
    }
  })
  await model.load()
  model.setQuery({ page: 2 })
  await model.load()
  assert.equal(seen.length, 2)
  assert.deepEqual(seen[1], { page: 2, per_page: 20 })
})

// ---- display helpers ---------------------------------------------------------

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})
