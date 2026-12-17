import test from 'node:test'
import assert from 'node:assert/strict'

import {
  MAX_PER_PAGE,
  KEYWORD_MAX_LEN,
  MID_VALUES,
  MID_LABELS,
  STATUS_PENDING,
  STATUS_APPROVED,
  PERMISSION_DENIED_MSG,
  runeCount,
  buildQuery,
  normalizeTarget,
  normalizeRow,
  midLabel,
  statusLabel,
  displayName,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/comments
// output ({code,data:{items,pagination},msg} through the GVA interceptor), not
// any real comment data. No network, no store.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: items.length, total_pages: 1 }) =>
  gvaOk({ items, pagination })

// The injected fetch in createListModel tests returns the *normalized* result,
// matching what api.js produces (parseGvaListResponse/parseHttpError output).
const okResult = (items, pagination = { page: 1, per_page: 20, total: items.length, total_pages: 1 }) => ({
  ok: true,
  items,
  pagination: { page: 1, per_page: 20, total: items.length, total_pages: 1, ...pagination }
})

const oneRow = (overrides = {}) => ({
  id: 1,
  mid: 1,
  rid: 100,
  pid: 0,
  user_id: 7,
  user_name: 'alice',
  name: '游客',
  ip: '127.0.0.1',
  content: '测试评论',
  status: STATUS_APPROVED,
  up: 3,
  down: 1,
  reply_count: 2,
  report: 0,
  created_at: '2026-12-18 10:00:00',
  target: { name: '测试影片', url: 'https://example.test/vod/100' },
  ...overrides
})

// ---- primitive helpers ------------------------------------------------------

test('runeCount counts Unicode code points, not UTF-16 units', () => {
  assert.equal(runeCount('abc'), 3)
  assert.equal(runeCount('💬'), 1)
  assert.equal(runeCount('评论'), 2)
  assert.equal(runeCount(undefined), 0)
})

// ---- query building ---------------------------------------------------------

test('buildQuery defaults page/per_page and omits unset filters', () => {
  assert.deepEqual(buildQuery(), { ok: true, query: { page: 1, per_page: 20 }, errors: [] })
  assert.deepEqual(
    buildQuery({ keyword: '  ', mid: null, rid: '', status: null, report: null, userId: '' }),
    { ok: true, query: { page: 1, per_page: 20 }, errors: [] }
  )
})

test('buildQuery trims keyword and keeps it within 100 code points', () => {
  assert.deepEqual(buildQuery({ keyword: '  你好  ' }), {
    ok: true,
    query: { page: 1, per_page: 20, keyword: '你好' },
    errors: []
  })
  const long = '长'.repeat(KEYWORD_MAX_LEN)
  assert.deepEqual(buildQuery({ keyword: long }), {
    ok: true,
    query: { page: 1, per_page: 20, keyword: long },
    errors: []
  })
  const out = buildQuery({ keyword: '长'.repeat(KEYWORD_MAX_LEN + 1) })
  assert.equal(out.ok, false)
  assert.equal(out.errors[0].field, 'keyword')
})

test('buildQuery emits the whitelisted numeric filters', () => {
  assert.deepEqual(
    buildQuery({ page: 2, perPage: 50, mid: 1, rid: '100', status: '0', report: '1', userId: '42' }),
    {
      ok: true,
      query: { page: 2, per_page: 50, mid: 1, rid: 100, status: 0, report: 1, user_id: 42 },
      errors: []
    }
  )
})

test('buildQuery keeps rid/user_id distinct from "not set" (rid=0 is invalid, user_id=0 is valid)', () => {
  assert.equal(buildQuery({ rid: 0 }).ok, false)
  assert.equal(buildQuery({ rid: '0' }).ok, false)
  assert.deepEqual(buildQuery({ userId: 0 }), {
    ok: true,
    query: { page: 1, per_page: 20, user_id: 0 },
    errors: []
  })
})

test('buildQuery rejects a mid outside the whitelist', () => {
  assert.equal(buildQuery({ mid: 0 }).ok, false)
  assert.equal(buildQuery({ mid: 4 }).ok, false)
  assert.equal(buildQuery({ mid: '13' }).ok, false)
})

test('buildQuery rejects invalid status/report/page/per_page', () => {
  assert.equal(buildQuery({ status: 2 }).ok, false)
  assert.equal(buildQuery({ report: '2' }).ok, false)
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: MAX_PER_PAGE + 1 }).ok, false)
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
})

test('buildQuery rejects leading-zero and non-digit numeric inputs', () => {
  assert.equal(buildQuery({ rid: '0100' }).ok, false)
  assert.equal(buildQuery({ userId: 'abc' }).ok, false)
  assert.equal(buildQuery({ rid: '1.5' }).ok, false)
})

test('buildQuery accepts every whitelisted mid value', () => {
  for (const m of MID_VALUES) {
    assert.deepEqual(buildQuery({ mid: m }), {
      ok: true,
      query: { page: 1, per_page: 20, mid: m },
      errors: []
    })
  }
})

// ---- row normalization ------------------------------------------------------

test('normalizeTarget maps {name,url} and null', () => {
  assert.deepEqual(normalizeTarget({ name: 'x', url: 'u' }), { name: 'x', url: 'u' })
  assert.equal(normalizeTarget(null), null)
  assert.equal(normalizeTarget('bad'), null)
})

test('normalizeRow whitelists fields, never invents unknown columns', () => {
  const out = normalizeRow(oneRow({ id: 7, password_hash: 'secret', extra: true }))
  assert.equal(out.id, 7)
  assert.equal(out.midLabel, MID_LABELS[1])
  assert.equal(out.statusLabel, '通过')
  assert.equal(out.replyCount, 2)
  assert.deepEqual(out.target, { name: '测试影片', url: 'https://example.test/vod/100' })
  assert.ok(!('password_hash' in out))
  assert.ok(!('extra' in out))
})

test('normalizeRow tolerates a missing target and null created_at', () => {
  const out = normalizeRow(oneRow({ target: null, created_at: null }))
  assert.equal(out.target, null)
  assert.equal(out.createdAt, '')
})

test('normalizeRow returns null for a non-object row', () => {
  assert.equal(normalizeRow(null), null)
  assert.equal(normalizeRow('x'), null)
})

// ---- display helpers --------------------------------------------------------

test('midLabel labels known mids and passes through unknown ones', () => {
  assert.equal(midLabel(1), '影片')
  assert.equal(midLabel(12), '漫画')
  assert.equal(midLabel(4), '4')
  assert.equal(midLabel(undefined), '-')
})

test('statusLabel maps 0/1 and passes through unknown values', () => {
  assert.equal(statusLabel(STATUS_APPROVED), '通过')
  assert.equal(statusLabel(STATUS_PENDING), '待审/屏蔽')
  assert.equal(statusLabel('1'), '通过')
  assert.equal(statusLabel('0'), '待审/屏蔽')
  assert.equal(statusLabel(2), '2')
})

test('displayName prefers the login name, falls back to the snapshot name', () => {
  assert.equal(displayName({ userName: 'alice', name: '游客' }), 'alice')
  assert.equal(displayName({ userName: '', name: '游客' }), '游客')
  assert.equal(displayName(null), '')
})

// ---- response envelope ------------------------------------------------------

test('parseListData maps a success payload strictly', () => {
  const out = parseListData({
    items: [oneRow(), oneRow({ id: 2, mid: 3, status: STATUS_PENDING, user_id: 0, user_name: '', name: '游客', report: 3 })],
    pagination: { page: 1, per_page: 20, total: 2, total_pages: 1 }
  })
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[1].statusLabel, '待审/屏蔽')
  assert.equal(out.items[1].report, 3)
  assert.equal(out.pagination.total, 2)
})

test('parseListData rejects missing items or pagination', () => {
  assert.equal(parseListData(null).ok, false)
  assert.equal(parseListData({ pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
})

test('parseGvaListResponse handles success / business error / permission denial', () => {
  const ok = parseGvaListResponse(gvaPage([oneRow()]))
  assert.equal(ok.ok, true)
  assert.equal(ok.items.length, 1)

  const biz = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数不合法' })
  assert.equal(biz.ok, false)
  assert.equal(biz.code, 'validation_failed')

  const denied = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
})

test('parseHttpError maps 401/403/422 and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }).code, 'forbidden')
  assert.equal(parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录' } } }).code, 'unauthorized')
  assert.equal(parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: 'x' } } }).code, 'validation_failed')
  assert.equal(parseHttpError({ message: 'net down' }).code, 'network')
})

// ---- state machine ----------------------------------------------------------

test('createListModel reaches success then empty and tracks pagination', async () => {
  const calls = []
  const fetchPage = async (query) => {
    calls.push(query)
    return okResult([oneRow()])
  }
  const model = createListModel({ fetchPage })
  model.setQuery({ keyword: 'x', mid: 1 })
  await model.load()
  assert.deepEqual(calls[0], { page: 1, per_page: 20, keyword: 'x', mid: 1 })
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)

  const empty = createListModel({ fetchPage: async () => okResult([]) })
  await empty.load()
  assert.equal(empty.state.phase, 'empty')
})

test('createListModel surfaces forbidden and error states', async () => {
  const forbidden = createListModel({
    fetchPage: async () => ({ ok: false, code: 'forbidden', message: '权限不足', httpStatus: 403 })
  })
  await forbidden.load()
  assert.equal(forbidden.state.phase, 'forbidden')

  const error = createListModel({
    fetchPage: async () => ({ ok: false, code: 'http_500', message: '服务异常', httpStatus: 500 })
  })
  await error.load()
  assert.equal(error.state.phase, 'error')

  // A thrown rejection is parsed by load() into the normalized network error.
  const net = createListModel({
    fetchPage: async () => {
      throw new Error('offline')
    }
  })
  await net.load()
  assert.equal(net.state.phase, 'error')
  assert.equal(net.state.error.code, 'network')
})

test('createListModel fails locally on an invalid query without calling fetch', async () => {
  let called = false
  const model = createListModel({ fetchPage: async () => { called = true; return okResult([]) } })
  model.setQuery({ rid: '0' })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('formatErrorTitle falls back to a generic title', () => {
  assert.equal(formatErrorTitle({ message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
})
