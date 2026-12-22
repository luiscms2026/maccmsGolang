import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PAGE_MAX,
  MAX_IDS,
  MAX_RANGE_DAYS,
  MID_LABELS,
  TYPE_LABELS,
  MID_OPTIONS,
  TYPE_OPTIONS,
  PERMISSION_DENIED_MSG,
  runeCount,
  midLabel,
  typeLabel,
  normalizeRow,
  buildQuery,
  validateDeleteIds,
  parseListData,
  parseGvaListResponse,
  parseGvaMutationResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — envelopes mirror the v11 GET/DELETE /admin/user-records
// contract, not any real member record data.

const row = (overrides = {}) => ({
  id: 1,
  user_id: 7,
  user_name: '测试会员',
  mid: 1,
  type: 4,
  rid: 42,
  title: '测试影片',
  sid: 1,
  nid: 2,
  points: 0,
  position: 120,
  duration: 3600,
  touch: 0,
  created_at: '2026-12-17 10:00:00',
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

test('constants match the v11 contract', () => {
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(MAX_IDS, 1000)
  assert.equal(MAX_RANGE_DAYS, 90)
  assert.equal(MID_LABELS[1], '视频')
  assert.equal(MID_LABELS[12], '漫画')
  assert.equal(TYPE_LABELS[2], '收藏')
  assert.ok(MID_OPTIONS.length >= 7)
  assert.ok(TYPE_OPTIONS.length >= 5)
  assert.equal(PERMISSION_DENIED_MSG, '权限不足')
})

test('runeCount counts code points, not UTF-16 surrogates', () => {
  assert.equal(runeCount('影视'), 2)
  assert.equal(runeCount(''), 0)
  assert.equal(runeCount(123), 0)
})

test('midLabel/typeLabel map known ids and degrade unknown/empty', () => {
  assert.equal(midLabel(1), '视频')
  assert.equal(midLabel(99), '99')
  assert.equal(midLabel(''), '-')
  assert.equal(typeLabel(4), '播放')
  assert.equal(typeLabel(null), '-')
})

test('normalizeRow maps a server row to typed view fields', () => {
  const n = normalizeRow(row())
  assert.equal(n.id, 1)
  assert.equal(n.userId, 7)
  assert.equal(n.userName, '测试会员')
  assert.equal(n.midLabel, '视频')
  assert.equal(n.typeLabel, '播放')
  assert.equal(n.title, '测试影片')
  assert.equal(n.createdAt, '2026-12-17 10:00:00')
  assert.equal(normalizeRow(null), null)
  assert.equal(normalizeRow('x'), null)
})

test('buildQuery accepts a full valid filter set', () => {
  const { ok, query, errors } = buildQuery({
    page: 2,
    perPage: 50,
    mid: 1,
    type: 4,
    userId: 7,
    from: '2026-12-01',
    to: '2026-12-17'
  })
  assert.equal(ok, true)
  assert.deepEqual(errors, [])
  assert.equal(query.page, 2)
  assert.equal(query.per_page, 50)
  assert.equal(query.mid, 1)
  assert.equal(query.type, 4)
  assert.equal(query.user_id, 7)
  assert.equal(query.from, '2026-12-01')
  assert.equal(query.to, '2026-12-17')
})

test('buildQuery defaults and omits unset filters', () => {
  const { ok, query } = buildQuery({})
  assert.equal(ok, true)
  assert.equal(query.page, DEFAULT_PAGE)
  assert.equal(query.per_page, DEFAULT_PER_PAGE)
  assert.equal('mid' in query, false)
  assert.equal('type' in query, false)
  assert.equal('user_id' in query, false)
  assert.equal('from' in query, false)
})

test('buildQuery rejects out-of-range page/per_page', () => {
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ page: PAGE_MAX + 1 }).ok, false)
  assert.equal(buildQuery({ perPage: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: 101 }).ok, false)
})

test('buildQuery rejects negative mid/type/user_id and non-numeric', () => {
  assert.equal(buildQuery({ mid: -1 }).ok, false)
  assert.equal(buildQuery({ type: 'abc' }).ok, false)
  assert.equal(buildQuery({ userId: -5 }).ok, false)
})

test('buildQuery allows 0 for mid/type/user_id (strict_uint)', () => {
  const { ok, query } = buildQuery({ mid: 0, type: 0, userId: 0 })
  assert.equal(ok, true)
  assert.equal(query.mid, 0)
  assert.equal(query.type, 0)
  assert.equal(query.user_id, 0)
})

test('buildQuery enforces from/to pairing and date validity', () => {
  assert.equal(buildQuery({ from: '2026-12-01' }).ok, false)
  assert.equal(buildQuery({ to: '2026-12-01' }).ok, false)
  assert.equal(buildQuery({ from: '2026-13-01', to: '2026-12-01' }).ok, false)
  assert.equal(buildQuery({ from: '2026-12-02', to: '2026-12-01' }).ok, false)
})

test('buildQuery rejects a range over MAX_RANGE_DAYS', () => {
  const { ok, errors } = buildQuery({ from: '2026-01-01', to: '2026-12-31' })
  assert.equal(ok, false)
  assert.ok(errors.some((e) => e.field === 'date_range'))
})

test('validateDeleteIds validates the ids list', () => {
  assert.equal(validateDeleteIds([1, 2, 3]).ok, true)
  assert.deepEqual(validateDeleteIds([1, 2, 3]).ids, [1, 2, 3])
  assert.equal(validateDeleteIds([]).ok, false)
  assert.equal(validateDeleteIds([0]).ok, false)
  assert.equal(validateDeleteIds([1.5]).ok, false)
  assert.equal(validateDeleteIds([1, -2]).ok, false)
  assert.equal(validateDeleteIds(Array.from({ length: MAX_IDS + 1 }, (_, i) => i + 1)).ok, false)
})

test('parseListData parses the GVA list payload strictly', () => {
  const res = parseListData({ items: [row()], pagination: pagination() })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].title, '测试影片')
  assert.equal(res.pagination.total, 1)

  assert.equal(parseListData({ items: 'x' }).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
})

test('parseGvaListResponse handles success and business error envelopes', () => {
  const ok = parseGvaListResponse(listEnvelope([row()], pagination()))
  assert.equal(ok.ok, true)
  assert.equal(ok.items.length, 1)

  const denied = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')

  const val = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' })
  assert.equal(val.ok, false)
  assert.equal(val.code, 'validation_failed')
})

test('parseGvaMutationResponse parses the delete {deleted:n} envelope', () => {
  const ok = parseGvaMutationResponse({ code: 0, data: { deleted: 3 }, msg: '成功' })
  assert.equal(ok.ok, true)
  assert.equal(ok.data.deleted, 3)

  const denied = parseGvaMutationResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
})

test('parseHttpError maps axios rejections to normalized errors', () => {
  assert.equal(parseHttpError({}).code, 'network')
  const forbidden = parseHttpError({
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
  })
  assert.equal(forbidden.code, 'forbidden')
  assert.equal(forbidden.httpStatus, 403)
  const notFound = parseHttpError({
    response: { status: 404, statusText: 'Not Found' }
  })
  assert.equal(notFound.code, 'http_404')
})

test('createListModel drives loading/success/empty/error/forbidden phases', async () => {
  let page = 1
  const fetchPage = async () => {
    if (page === 1) {
      return parseGvaListResponse(listEnvelope([row()], pagination()))
    }
    return parseGvaListResponse(listEnvelope([], pagination({ total: 0, total_pages: 0 })))
  }
  const model = createListModel({ fetchPage })
  await model.load()
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)

  page = 2
  await model.load()
  assert.equal(model.state.phase, 'empty')

  const denied = createListModel({
    fetchPage: async () => parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  })
  await denied.load()
  assert.equal(denied.state.phase, 'forbidden')
})

test('formatErrorTitle composes the alert title', () => {
  assert.equal(formatErrorTitle({ message: '加载失败' }), '加载失败')
  assert.equal(formatErrorTitle(null), '加载失败')
})
