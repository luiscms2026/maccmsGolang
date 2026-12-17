import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PAGE_MAX,
  KEYWORD_MAX_LEN,
  MID_LABELS,
  MID_FILTER_OPTIONS,
  runeCount,
  normalizeRow,
  midLabel,
  buildQuery,
  parseListData,
  parseRefreshData,
  parseGvaListResponse,
  parseRefreshResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle,
  formatRefreshMessage
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/search-logs
// and POST /admin/search-logs/refresh-hot output
// (server/api/v1/search/admin/searchlog.go), not any real search log data.

const row = (overrides = {}) => ({
  id: 1,
  user_id: 0,
  mid: 1,
  keyword: 'test',
  lang: 'zh-Hans',
  created_at: '2026-12-17 10:00:00',
  ...overrides
})

const listEnvelope = (items, pagination) => ({
  code: 0,
  data: { items, pagination },
  msg: '成功'
})

const refreshEnvelope = (payload) => ({
  code: 0,
  data: payload,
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

test('MID_LABELS carries the v11 search_query_log mid mapping', () => {
  assert.deepEqual(MID_LABELS, {
    0: '全部',
    1: '影片',
    2: '文章',
    3: '专题',
    8: '演员',
    9: '角色',
    11: '网站',
    12: '漫画'
  })
})

test('MID_FILTER_OPTIONS exposes every mid as a numeric value', () => {
  assert.equal(MID_FILTER_OPTIONS.length, Object.keys(MID_LABELS).length)
  for (const opt of MID_FILTER_OPTIONS) {
    assert.equal(typeof opt.value, 'number')
    assert.equal(opt.label, MID_LABELS[opt.value])
  }
})

// ---- runeCount --------------------------------------------------------------

test('runeCount counts Unicode code points, not UTF-16 code units', () => {
  assert.equal(runeCount('abc'), 3)
  assert.equal(runeCount(''), 0)
  assert.equal(runeCount('你好'), 2)
  assert.equal(runeCount('🎬'), 1) // surrogate pair = 1 code point
  assert.equal(runeCount('a🎬b'), 3)
  assert.equal(runeCount(null), 0)
})

// ---- midLabel / normalizeRow --------------------------------------------------

test('midLabel maps known mids and shows unknown values as raw numbers', () => {
  assert.equal(midLabel(0), '全部')
  assert.equal(midLabel(1), '影片')
  assert.equal(midLabel(12), '漫画')
  assert.equal(midLabel(999), '999')
  assert.equal(midLabel('1'), '影片')
  assert.equal(midLabel(undefined), '-')
})

test('normalizeRow whitelists the six DTO fields and never invents fields', () => {
  const out = normalizeRow(row({ id: 7, user_id: 42, mid: 12, keyword: 'x', lang: 'en', created_at: '2026-12-17 09:00:00', secret: 'leak' }))
  assert.deepEqual(out, {
    id: 7,
    userId: 42,
    mid: 12,
    midLabel: '漫画',
    keyword: 'x',
    lang: 'en',
    createdAt: '2026-12-17 09:00:00'
  })
  assert.ok(!('secret' in out))
  assert.ok(!('user_id' in out))
  assert.ok(!('created_at' in out))
})

test('normalizeRow maps null created_at to empty and tolerates missing fields', () => {
  assert.equal(normalizeRow(row({ created_at: null })).createdAt, '')
  assert.equal(normalizeRow(row({ created_at: undefined })).createdAt, '')
  const minimal = normalizeRow(row({ keyword: null, lang: null }))
  assert.equal(minimal.keyword, '')
  assert.equal(minimal.lang, '')
})

test('normalizeRow drops non-object rows', () => {
  assert.equal(normalizeRow(null), null)
  assert.equal(normalizeRow('x'), null)
})

// ---- buildQuery ----------------------------------------------------------------

test('buildQuery defaults page/per_page and omits empty filters', () => {
  assert.deepEqual(buildQuery(), { ok: true, query: { page: 1, per_page: 20 }, errors: [] })
  assert.deepEqual(
    buildQuery({ keyword: '  ', mid: null }),
    { ok: true, query: { page: 1, per_page: 20 }, errors: [] }
  )
})

test('buildQuery trims keyword and keeps mid=0 distinct from no filter', () => {
  assert.deepEqual(
    buildQuery({ page: 3, perPage: 50, keyword: '  阿凡达 ', mid: 1 }),
    { ok: true, query: { page: 3, per_page: 50, keyword: '阿凡达', mid: 1 }, errors: [] }
  )
  assert.deepEqual(
    buildQuery({ mid: 0 }),
    { ok: true, query: { page: 1, per_page: 20, mid: 0 }, errors: [] }
  )
  assert.deepEqual(
    buildQuery({ mid: '' }),
    { ok: true, query: { page: 1, per_page: 20 }, errors: [] }
  )
})

test('buildQuery accepts a digit-string mid', () => {
  assert.deepEqual(
    buildQuery({ mid: '12' }),
    { ok: true, query: { page: 1, per_page: 20, mid: 12 }, errors: [] }
  )
})

test('buildQuery rejects invalid pagination', () => {
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ page: PAGE_MAX + 1 }).ok, false)
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: MAX_PER_PAGE + 1 }).ok, false)
})

test('buildQuery rejects keyword longer than 128 code points', () => {
  const long = 'a'.repeat(KEYWORD_MAX_LEN + 1)
  const res = buildQuery({ keyword: long })
  assert.equal(res.ok, false)
  assert.equal(res.errors[0].field, 'keyword')
  // exactly at the bound is accepted
  assert.equal(buildQuery({ keyword: 'a'.repeat(KEYWORD_MAX_LEN) }).ok, true)
})

test('buildQuery rejects a negative or fractional mid', () => {
  assert.equal(buildQuery({ mid: -1 }).ok, false)
  assert.equal(buildQuery({ mid: 1.5 }).ok, false)
  assert.equal(buildQuery({ mid: 'abc' }).ok, false)
})

// ---- response parsing ---------------------------------------------------------

test('parseListData maps items + pagination and drops malformed rows', () => {
  const data = {
    items: [row(), row({ id: 2, mid: 0, created_at: null }), null, 'junk'],
    pagination: pagination({ total: 2, total_pages: 1 })
  }
  const out = parseListData(data)
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].id, 1)
  assert.equal(out.items[1].midLabel, '全部')
  assert.equal(out.items[1].createdAt, '')
  assert.deepEqual(out.pagination, { page: 1, per_page: 20, total: 2, total_pages: 1 })
})

test('parseListData rejects missing items/pagination as invalid_response', () => {
  assert.equal(parseListData({}).ok, false)
  assert.equal(parseListData(null).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
  assert.equal(parseListData({ items: [], pagination: null }).ok, false)
  // an empty pagination object falls back to the defaults (not invalid_response)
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

test('parseRefreshData maps the {locked,batches,rows,aborted} shape', () => {
  assert.deepEqual(parseRefreshData({ locked: true, batches: 2, rows: 15, aborted: false }), {
    ok: true,
    locked: true,
    batches: 2,
    rows: 15,
    aborted: false
  })
  assert.deepEqual(parseRefreshData({}), {
    ok: true,
    locked: false,
    batches: 0,
    rows: 0,
    aborted: false
  })
  assert.equal(parseRefreshData(null).ok, false)
})

test('parseRefreshResponse maps success and permission-denied envelopes', () => {
  const ok = parseRefreshResponse(refreshEnvelope({ locked: true, batches: 1, rows: 3, aborted: false }))
  assert.deepEqual(ok, { ok: true, locked: true, batches: 1, rows: 3, aborted: false })

  const denied = parseRefreshResponse({ code: 7, data: {}, msg: '权限不足' })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
  assert.equal(denied.httpStatus, 200)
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
      query: { page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, keyword: '', mid: -1 }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('createListModel.setQuery merges and preserves other query keys', () => {
  const model = createListModel({ fetchPage: async () => ({ ok: true, items: [], pagination: pagination() }) })
  model.setQuery({ keyword: 'x', mid: 1 })
  model.setQuery({ page: 3 })
  assert.deepEqual(model.state.query, {
    page: 3,
    perPage: DEFAULT_PER_PAGE,
    keyword: 'x',
    mid: 1
  })
})

// ---- display helpers -----------------------------------------------------------

test('formatErrorTitle falls back for missing messages', () => {
  assert.equal(formatErrorTitle({ message: '内部错误' }), '内部错误')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({}), '加载失败')
})

test('formatRefreshMessage summarizes locked/aborted/no-lock outcomes', () => {
  assert.equal(
    formatRefreshMessage({ locked: true, batches: 3, rows: 20, aborted: false }),
    '刷新完成：写入 20 条热词（3 批）'
  )
  assert.equal(
    formatRefreshMessage({ locked: false, batches: 0, rows: 0, aborted: false }),
    '刷新未执行：热词刷新任务正被其它进程处理'
  )
  assert.equal(
    formatRefreshMessage({ locked: true, batches: 2, rows: 7, aborted: true }),
    '刷新被中止：已写入 7 条（2 批）'
  )
})
