import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_MAX,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  TYPE_JSON,
  TYPE_XML,
  MID_VOD,
  MID_ART,
  MID_ACTOR,
  MID_ROLE,
  MID_WEBSITE,
  MID_MANGA,
  OPT_ALL,
  OPT_INSERT_ONLY,
  OPT_UPDATE_ONLY,
  CHECK_UNKNOWN,
  CHECK_OK,
  CHECK_FAILED,
  URLROLE_REPLACE,
  URLROLE_MERGE,
  SECRET_MASK,
  PERMISSION_DENIED_MSG,
  COLLECT_FIELDS,
  normalizeCollect,
  typeLabel,
  typeTagType,
  midLabel,
  optLabel,
  checkStatusLabel,
  checkStatusTagType,
  urlroleLabel,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// 仅合成数据 —— 信封镜像 Go 服务端 GET /admin/collects 的输出
// （collects.go List 的 OkWithData），不是任何真实资源站数据。

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const row = (overrides = {}) => ({
  id: 1,
  name: '测试源',
  url: 'http://api.example.com/api.php/provide/vod/?ac=list',
  type: TYPE_JSON,
  mid: MID_VOD,
  appid: 'app-1',
  appkey: SECRET_MASK,
  param: '',
  filter: 0,
  filter_from: [],
  filter_year: [],
  opt: OPT_ALL,
  sync_pic_opt: 0,
  binding: {},
  inrule: ['a'],
  uprule: ['a', 'b'],
  urlrole: URLROLE_REPLACE,
  check_status: CHECK_UNKNOWN,
  checked_at: null,
  check_latency_ms: null,
  check_error: '',
  created_at: '2026-01-01 00:00:00',
  updated_at: '2026-01-02 00:00:00',
  ...overrides
})

// ---- 契约常量 -------------------------------------------------------------

test('contract constants mirror the v11 pagination and collect enums', () => {
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(TYPE_JSON, 1)
  assert.equal(TYPE_XML, 2)
  assert.equal(MID_VOD, 1)
  assert.equal(MID_ART, 2)
  assert.equal(MID_ACTOR, 8)
  assert.equal(MID_ROLE, 9)
  assert.equal(MID_WEBSITE, 11)
  assert.equal(MID_MANGA, 12)
  assert.equal(OPT_ALL, 0)
  assert.equal(OPT_INSERT_ONLY, 1)
  assert.equal(OPT_UPDATE_ONLY, 2)
  assert.equal(CHECK_UNKNOWN, 0)
  assert.equal(CHECK_OK, 1)
  assert.equal(CHECK_FAILED, 2)
  assert.equal(URLROLE_REPLACE, 0)
  assert.equal(URLROLE_MERGE, 1)
  assert.equal(SECRET_MASK, '********')
})

test('COLLECT_FIELDS pins the 24 collectView wire fields', () => {
  assert.deepEqual(COLLECT_FIELDS, [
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
})

// ---- 行归一化 -------------------------------------------------------------

test('normalizeCollect whitelists collect fields and never invents columns', () => {
  const out = normalizeCollect(
    row({ id: 7, mid: MID_ART, type: TYPE_XML, secret: 'x', plaintext_appkey: 'real-key' })
  )
  assert.equal(out.id, 7)
  assert.equal(out.name, '测试源')
  assert.equal(out.url, 'http://api.example.com/api.php/provide/vod/?ac=list')
  assert.equal(out.type, TYPE_XML)
  assert.equal(out.typeLabel, 'XML')
  assert.equal(out.mid, MID_ART)
  assert.equal(out.midLabel, '文章')
  assert.equal(out.appkey, SECRET_MASK)
  assert.equal(out.checkStatusLabel, '未知')
  assert.ok(!('secret' in out))
  assert.ok(!('plaintext_appkey' in out))
})

test('normalizeCollect returns null for a non-object row', () => {
  assert.equal(normalizeCollect(null), null)
  assert.equal(normalizeCollect('x'), null)
  assert.equal(normalizeCollect(undefined), null)
})

test('normalizeCollect applies safe defaults for missing/null fields', () => {
  const out = normalizeCollect({ id: 1 })
  assert.equal(out.name, '')
  assert.equal(out.url, '')
  assert.equal(out.type, 0)
  assert.equal(out.typeLabel, '未知')
  assert.equal(out.mid, 0)
  assert.equal(out.midLabel, '未知')
  assert.deepEqual(out.filter_from, [])
  assert.deepEqual(out.filter_year, [])
  assert.deepEqual(out.inrule, [])
  assert.deepEqual(out.uprule, [])
  assert.deepEqual(out.binding, {})
  assert.equal(out.checked_at, '')
  assert.equal(out.check_latency_ms, null)
  assert.equal(out.check_error, '')
})

test('normalizeCollect normalizes arrays/maps/binding', () => {
  const out = normalizeCollect(
    row({
      filter_from: ['ckm3u8', 'wjm3u8'],
      filter_year: [2024, 2025],
      inrule: ['a', 'b'],
      uprule: ['g'],
      binding: { 剧情: 12, 动作: 7 },
      check_status: CHECK_OK,
      checked_at: '2026-01-02 10:00:00',
      check_latency_ms: 42
    })
  )
  assert.deepEqual(out.filter_from, ['ckm3u8', 'wjm3u8'])
  assert.deepEqual(out.filter_year, [2024, 2025])
  assert.deepEqual(out.inrule, ['a', 'b'])
  assert.deepEqual(out.uprule, ['g'])
  assert.deepEqual(out.binding, { 剧情: 12, 动作: 7 })
  assert.equal(out.checkStatusLabel, '正常')
  assert.equal(out.checkStatusTagType, 'success')
  assert.equal(out.checked_at, '2026-01-02 10:00:00')
  assert.equal(out.check_latency_ms, 42)
})

// ---- 枚举文案 -------------------------------------------------------------

test('typeLabel/typeTagType map 1/2 and unknown', () => {
  assert.equal(typeLabel(TYPE_JSON), 'JSON')
  assert.equal(typeLabel(TYPE_XML), 'XML')
  assert.equal(typeLabel(3), '未知')
  assert.equal(typeLabel(undefined), '未知')
  assert.equal(typeTagType(TYPE_JSON), 'success')
  assert.equal(typeTagType(TYPE_XML), 'warning')
  assert.equal(typeTagType(99), 'info')
})

test('midLabel maps all six content types', () => {
  assert.equal(midLabel(MID_VOD), '影片')
  assert.equal(midLabel(MID_ART), '文章')
  assert.equal(midLabel(MID_ACTOR), '演员')
  assert.equal(midLabel(MID_ROLE), '角色')
  assert.equal(midLabel(MID_WEBSITE), '站点')
  assert.equal(midLabel(MID_MANGA), '漫画')
  assert.equal(midLabel(5), '未知')
  assert.equal(midLabel(undefined), '未知')
})

test('optLabel maps 0/1/2 and unknown', () => {
  assert.equal(optLabel(OPT_ALL), '新增+更新')
  assert.equal(optLabel(OPT_INSERT_ONLY), '只新增')
  assert.equal(optLabel(OPT_UPDATE_ONLY), '只更新')
  assert.equal(optLabel(9), '未知')
})

test('checkStatusLabel/checkStatusTagType map 0/1/2', () => {
  assert.equal(checkStatusLabel(CHECK_OK), '正常')
  assert.equal(checkStatusLabel(CHECK_FAILED), '失败')
  assert.equal(checkStatusLabel(CHECK_UNKNOWN), '未知')
  assert.equal(checkStatusLabel(undefined), '未知')
  assert.equal(checkStatusTagType(CHECK_OK), 'success')
  assert.equal(checkStatusTagType(CHECK_FAILED), 'danger')
  assert.equal(checkStatusTagType(CHECK_UNKNOWN), 'info')
})

test('urlroleLabel maps 0/1 and unknown', () => {
  assert.equal(urlroleLabel(URLROLE_REPLACE), '替换')
  assert.equal(urlroleLabel(URLROLE_MERGE), '并集去重')
  assert.equal(urlroleLabel(7), '未知')
})

// ---- 查询构建（正例）------------------------------------------------------

test('buildQuery applies the 1/20 defaults', () => {
  assert.deepEqual(buildQuery(), { ok: true, query: { page: 1, per_page: 20 }, errors: [] })
})

test('buildQuery accepts valid page/per_page bounds', () => {
  assert.deepEqual(buildQuery({ page: 2, perPage: 50 }), {
    ok: true,
    query: { page: 2, per_page: 50 },
    errors: []
  })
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

// ---- 查询构建（反例）------------------------------------------------------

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

// ---- GVA 信封解析 ---------------------------------------------------------

test('parseGvaListResponse parses the GVA success envelope', () => {
  const res = parseGvaListResponse(gvaPage([row()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '测试源')
  assert.equal(res.items[0].midLabel, '影片')
  assert.equal(res.items[0].appkey, SECRET_MASK)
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
  const res = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' }, 422)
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
  const raw = {
    status: 200,
    data: { items: [row()], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } }
  }
  assert.equal(parseGvaListResponse(raw).ok, true)
  assert.equal(parseGvaListResponse({ status: 200, data: {} }).ok, false)
  assert.equal(parseGvaListResponse(null).code, 'invalid_response')
})

test('parseListData is strict: missing items/pagination are invalid, not empty success', () => {
  assert.equal(parseListData({ status: 'ok' }).ok, false)
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
  assert.equal(parseListData({ items: [] }).ok, false) // missing pagination
  assert.equal(parseListData(null).ok, false)
})

test('parseListData drops malformed rows but keeps the page', () => {
  const res = parseListData({
    items: [row(), null, 'bad'],
    pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
  })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '测试源')
})

// ---- HTTP 错误映射 --------------------------------------------------------

test('parseHttpError maps the GVA error envelope (403 forbidden with machine code)', () => {
  const res = parseHttpError({
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: PERMISSION_DENIED_MSG } }
  })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
  assert.equal(res.httpStatus, 403)
})

test('parseHttpError maps 401 JWT (data=null) to unauthorized with server msg', () => {
  const res = parseHttpError({
    response: { status: 401, data: { code: 7, data: null, msg: '未登录或非法访问，请登录' } }
  })
  assert.equal(res.code, 'unauthorized')
  assert.equal(res.message, '未登录或非法访问，请登录')
})

test('parseHttpError maps 422 to validation_failed via machine code', () => {
  const res = parseHttpError({
    response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } }
  })
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseHttpError maps 404 to not_found via machine code', () => {
  const res = parseHttpError({
    response: { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '资源站不存在' } }
  })
  assert.equal(res.code, 'not_found')
  assert.equal(res.message, '资源站不存在')
})

test('parseHttpError maps 403 without machine code via HTTP status', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: {}, msg: PERMISSION_DENIED_MSG } } })
  assert.equal(res.code, 'forbidden')
})

test('parseHttpError maps non-GVA bodies and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 404, data: 'not found' } }).code, 'http_404')
  assert.equal(parseHttpError({ response: { status: 422, data: {} } }).code, 'validation_failed')
  assert.equal(parseHttpError({}).code, 'network')
  assert.equal(parseHttpError({}).httpStatus, 0)
})

// ---- 列表状态机 -----------------------------------------------------------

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
      throw { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: PERMISSION_DENIED_MSG } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps other failures to the error state', async () => {
  const model = createListModel({
    fetchPage: async () => {
      throw {}
    }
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

// ---- 展示工具 -------------------------------------------------------------

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: PERMISSION_DENIED_MSG }), PERMISSION_DENIED_MSG)
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})
