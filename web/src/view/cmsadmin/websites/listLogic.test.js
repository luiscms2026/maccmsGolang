import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_MAX,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  MAX_TYPE_ID,
  MAX_LEVEL,
  MAX_WD_LENGTH,
  STATUS_PENDING,
  STATUS_APPROVED,
  UNLOCKED,
  LOCKED,
  ALLOWED_ORDERS,
  DEFAULT_ORDER,
  ALLOWED_PIC,
  WEBSITE_FIELDS,
  PERMISSION_DENIED_MSG,
  hasDisallowedChar,
  normalizeWebsite,
  statusLabel,
  statusTagType,
  lockedLabel,
  lockedTagType,
  orderLabel,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// 合成数据：信封镜像 server/api/v1/cmsadmin/websites/websites.go List 的输出
// （websiteListItemView + pagination），不是任何真实网址数据。

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const row = (overrides = {}) => ({
  id: 1,
  type_id: 11,
  type_id_1: 0,
  name: '示例导航',
  en: 'example',
  status: STATUS_APPROVED,
  sort: 0,
  level: 1,
  is_locked: UNLOCKED,
  jump_url: 'https://example.com',
  pic: 'https://example.com/logo.png',
  hits: 100,
  hits_day: 10,
  hits_week: 30,
  hits_month: 80,
  updated_at: '2026-03-01 00:00:00',
  recycled_at: null,
  ...overrides
})

// ---- 契约常量 ------------------------------------------------------------------

test('contract constants mirror the v11 list projection and bounds', () => {
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(MAX_TYPE_ID, 65535)
  assert.equal(MAX_LEVEL, 9)
  assert.equal(MAX_WD_LENGTH, 100)
  assert.equal(DEFAULT_ORDER, 'updated_at')
  assert.deepEqual(ALLOWED_ORDERS, ['updated_at', 'id', 'hits', 'hits_day', 'hits_week', 'hits_month'])
  assert.deepEqual(ALLOWED_PIC, ['empty', 'external', 'sync_failed'])
  assert.deepEqual(WEBSITE_FIELDS, [
    'id', 'type_id', 'type_id_1', 'name', 'en', 'status', 'sort', 'level',
    'is_locked', 'jump_url', 'pic', 'hits', 'hits_day', 'hits_week',
    'hits_month', 'updated_at', 'recycled_at'
  ])
})

// ---- 行归一化 ------------------------------------------------------------------

test('normalizeWebsite whitelists the 17 list fields and never invents columns', () => {
  const out = normalizeWebsite(
    row({ id: 7, created_at: '2026-01-01', sub: 'secret', status: STATUS_PENDING, is_locked: LOCKED })
  )
  assert.deepEqual(out, {
    id: 7,
    type_id: 11,
    type_id_1: 0,
    name: '示例导航',
    en: 'example',
    status: 0,
    statusLabel: '待审核',
    sort: 0,
    level: 1,
    is_locked: 1,
    lockedLabel: '已锁定',
    jump_url: 'https://example.com',
    pic: 'https://example.com/logo.png',
    hits: 100,
    hits_day: 10,
    hits_week: 30,
    hits_month: 80,
    updated_at: '2026-03-01 00:00:00',
    recycled_at: null
  })
  assert.ok(!('created_at' in out))
  assert.ok(!('sub' in out))
})

test('normalizeWebsite returns null for a non-object row', () => {
  assert.equal(normalizeWebsite(null), null)
  assert.equal(normalizeWebsite('x'), null)
  assert.equal(normalizeWebsite(undefined), null)
})

test('normalizeWebsite applies safe defaults for missing/null fields', () => {
  const out = normalizeWebsite({ id: 1 })
  assert.equal(out.name, '')
  assert.equal(out.en, '')
  assert.equal(out.status, 0)
  assert.equal(out.statusLabel, '待审核')
  assert.equal(out.is_locked, 0)
  assert.equal(out.lockedLabel, '正常')
  assert.equal(out.jump_url, '')
  assert.equal(out.hits, 0)
  assert.equal(out.recycled_at, null)
})

test('normalizeWebsite keeps a non-null recycled_at as a string', () => {
  const out = normalizeWebsite(row({ recycled_at: '2026-02-01 00:00:00' }))
  assert.equal(out.recycled_at, '2026-02-01 00:00:00')
})

test('statusLabel/statusTagType map 1/0 to 已审核/待审核 and unknown to 未知', () => {
  assert.equal(statusLabel(1), '已审核')
  assert.equal(statusLabel('1'), '已审核')
  assert.equal(statusLabel(0), '待审核')
  assert.equal(statusLabel('0'), '待审核')
  assert.equal(statusLabel(2), '未知')
  assert.equal(statusLabel(undefined), '未知')
  assert.equal(statusTagType(1), 'success')
  assert.equal(statusTagType(0), 'info')
})

test('lockedLabel/lockedTagType map 1/0 to 已锁定/正常 and unknown to 未知', () => {
  assert.equal(lockedLabel(1), '已锁定')
  assert.equal(lockedLabel('1'), '已锁定')
  assert.equal(lockedLabel(0), '正常')
  assert.equal(lockedLabel('0'), '正常')
  assert.equal(lockedLabel(2), '未知')
  assert.equal(lockedLabel(undefined), '未知')
  assert.equal(lockedTagType(1), 'warning')
  assert.equal(lockedTagType(0), 'success')
})

test('orderLabel maps the order enum and falls back to the raw key', () => {
  assert.equal(orderLabel('updated_at'), '更新时间')
  assert.equal(orderLabel('id'), 'ID')
  assert.equal(orderLabel('hits'), '总点击')
  assert.equal(orderLabel('bogus'), 'bogus')
})

// ---- 查询参数构建（正例） --------------------------------------------------------

test('buildQuery applies the 1/20/updated_at/recycle=0 defaults', () => {
  assert.deepEqual(buildQuery(), {
    ok: true,
    query: { page: 1, per_page: 20, order: 'updated_at', recycle: 0 },
    errors: []
  })
})

test('buildQuery accepts valid pagination/order bounds', () => {
  assert.deepEqual(buildQuery({ page: 2, perPage: 50, order: 'hits' }), {
    ok: true,
    query: { page: 2, per_page: 50, order: 'hits', recycle: 0 },
    errors: []
  })
  assert.equal(buildQuery({ page: PAGE_MAX, perPage: MAX_PER_PAGE }).ok, true)
  assert.equal(buildQuery({ page: 1, perPage: 1 }).ok, true)
})

test('buildQuery accepts digit-only strings for robustness', () => {
  assert.deepEqual(buildQuery({ page: '3', perPage: '30' }), {
    ok: true,
    query: { page: 3, per_page: 30, order: 'updated_at', recycle: 0 },
    errors: []
  })
})

test('buildQuery emits optional filters only when present', () => {
  const { ok, query } = buildQuery({
    typeId: 11,
    level: 5,
    status: LOCKED,
    audit: STATUS_APPROVED,
    pic: 'empty',
    wd: '导航'
  })
  assert.equal(ok, true)
  assert.deepEqual(query, {
    page: 1,
    per_page: 20,
    order: 'updated_at',
    recycle: 0,
    type_id: 11,
    level: 5,
    status: 1,
    audit: 1,
    pic: 'empty',
    wd: '导航'
  })
})

test('buildQuery maps recycle booleans to 0/1', () => {
  assert.equal(buildQuery({ recycle: true }).query.recycle, 1)
  assert.equal(buildQuery({ recycle: '1' }).query.recycle, 1)
  assert.equal(buildQuery({ recycle: false }).query.recycle, 0)
  assert.equal(buildQuery({ recycle: '0' }).query.recycle, 0)
})

test('buildQuery accepts level 0 (lower bound) and type_id upper bound', () => {
  assert.equal(buildQuery({ level: 0 }).ok, true)
  assert.equal(buildQuery({ level: 0 }).query.level, 0)
  assert.equal(buildQuery({ typeId: MAX_TYPE_ID }).ok, true)
})

// ---- 查询参数构建（反例） --------------------------------------------------------

test('buildQuery rejects out-of-range and non-integer page', () => {
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ page: -1 }).ok, false)
  assert.equal(buildQuery({ page: PAGE_MAX + 1 }).ok, false)
  assert.equal(buildQuery({ page: 1.5 }).ok, false)
  assert.equal(buildQuery({ page: '2.5' }).ok, false)
  assert.equal(buildQuery({ page: '01' }).ok, false)
  assert.equal(buildQuery({ page: null }).ok, false)
})

test('buildQuery rejects out-of-range and non-integer per_page', () => {
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: 101 }).ok, false)
  assert.equal(buildQuery({ perPage: -1 }).ok, false)
  assert.equal(buildQuery({ perPage: 1.5 }).ok, false)
  assert.equal(buildQuery({ perPage: 'abc' }).ok, false)
})

test('buildQuery rejects illegal order', () => {
  assert.equal(buildQuery({ order: 'bogus' }).ok, false)
  assert.equal(buildQuery({ order: 123 }).ok, false)
})

test('buildQuery rejects illegal recycle', () => {
  assert.equal(buildQuery({ recycle: 2 }).ok, false)
  assert.equal(buildQuery({ recycle: 'x' }).ok, false)
})

test('buildQuery rejects illegal filter fields', () => {
  assert.equal(buildQuery({ typeId: 0 }).ok, false)
  assert.equal(buildQuery({ typeId: 65536 }).ok, false)
  assert.equal(buildQuery({ typeId: '01' }).ok, false)
  assert.equal(buildQuery({ level: 10 }).ok, false)
  assert.equal(buildQuery({ level: -1 }).ok, false)
  assert.equal(buildQuery({ status: 2 }).ok, false)
  assert.equal(buildQuery({ audit: 2 }).ok, false)
  assert.equal(buildQuery({ pic: 'bogus' }).ok, false)
})

test('buildQuery rejects wd over length or with control chars', () => {
  assert.equal(buildQuery({ wd: 'x'.repeat(101) }).ok, false)
  assert.equal(buildQuery({ wd: 'a\x00b' }).ok, false)
  assert.equal(buildQuery({ wd: 'a\u2028b' }).ok, false)
  assert.equal(buildQuery({ wd: 123 }).ok, false)
})

test('buildQuery only ever emits whitelisted keys', () => {
  const { ok, query } = buildQuery({ page: 2, perPage: 30, order: 'id' })
  assert.equal(ok, true)
  assert.deepEqual(Object.keys(query).sort(), ['order', 'page', 'per_page', 'recycle'])
})

test('hasDisallowedChar mirrors FormatCharGuard for control/format chars', () => {
  assert.equal(hasDisallowedChar('a\x00b'), true)
  assert.equal(hasDisallowedChar('a\x7Fb'), true)
  assert.equal(hasDisallowedChar('a\u2028b'), true)
  assert.equal(hasDisallowedChar('正常文本'), false)
})

// ---- GVA 信封解析 ---------------------------------------------------------------

test('parseGvaListResponse parses the GVA success envelope', () => {
  const res = parseGvaListResponse(gvaPage([row()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '示例导航')
  assert.equal(res.items[0].statusLabel, '已审核')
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
  assert.equal(parseListData({ status: 'ok' }).ok, false)
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
  assert.equal(parseListData({ items: [] }).ok, false)
  assert.equal(parseListData(null).ok, false)
})

test('parseListData drops malformed rows but keeps the page', () => {
  const res = parseListData({ items: [row(), null, 'bad'], pagination: { total: 1 } })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '示例导航')
})

// ---- HTTP 错误映射 ---------------------------------------------------------------

test('parseHttpError maps the GVA error envelope (403 forbidden with machine code)', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, '权限不足')
  assert.equal(res.httpStatus, 403)
})

test('parseHttpError maps 401 JWT (data=null) to unauthorized with server msg', () => {
  const res = parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录或身份无效' } } })
  assert.equal(res.code, 'unauthorized')
  assert.equal(res.message, '未登录或身份无效')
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

// ---- 列表状态机 ------------------------------------------------------------------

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
  assert.deepEqual(calls[0], { page: 1, per_page: 20, order: 'updated_at', recycle: 0 })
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
  assert.deepEqual(seen[1], { page: 2, per_page: 20, order: 'updated_at', recycle: 0 })
})

test('list model sends filters from the query state', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage([row()]))
    }
  })
  model.setQuery({ audit: STATUS_APPROVED, status: LOCKED, level: 3, typeId: 11, wd: '导航', recycle: 1, order: 'hits' })
  await model.load()
  assert.deepEqual(seen[0], {
    page: 1, per_page: 20, order: 'hits', recycle: 1,
    type_id: 11, level: 3, status: 1, audit: 1, wd: '导航'
  })
})

// ---- 展示辅助 -------------------------------------------------------------------

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})
