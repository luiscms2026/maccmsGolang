import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  GOODS_TYPES,
  GOODS_TYPE_LABELS,
  GOODS_STATUS_ON,
  GOODS_STATUS_OFF,
  buildGoodsQuery,
  buildOrdersQuery,
  validateGoods,
  validateDeleteIds,
  goodsTypeLabel,
  goodsStatusLabel,
  orderStatusLabel,
  normalizeGoods,
  normalizeOrder,
  parseListResponse,
  parseMutationResponse,
  parseHttpError,
  formatErrorTitle
} from './mallLogic.js'

const goodsRow = (overrides = {}) => ({
  id: 1,
  name: '测试会员卡',
  type: 'vip',
  points: 1000,
  stock: 99,
  sort: 1,
  status: GOODS_STATUS_ON,
  ext: {},
  created_at: '2026-12-17 10:00:00',
  updated_at: '2026-12-17 10:00:00',
  ...overrides
})

const orderRow = (overrides = {}) => ({
  id: 1,
  user_id: 7,
  goods_id: 1,
  goods_name: '测试会员卡',
  goods_type: 'vip',
  points: 1000,
  quantity: 1,
  status: 0,
  snapshot: {},
  delivery: {},
  completed_at: null,
  created_at: '2026-12-17 10:00:00',
  ...overrides
})

const listEnvelope = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) => ({
  code: 0,
  data: { items, pagination },
  msg: '成功'
})

test('goods type/status constants match the v11 contract', () => {
  assert.deepEqual(GOODS_TYPES, ['vip', 'card', 'download_quota', 'entity'])
  assert.equal(GOODS_TYPE_LABELS.vip, '会员')
  assert.equal(GOODS_STATUS_ON, 1)
  assert.equal(GOODS_STATUS_OFF, 0)
})

test('buildGoodsQuery validates and emits whitelisted keys', () => {
  const { ok, query } = buildGoodsQuery({ page: 2, perPage: 50, status: 1, type: 'vip', wd: '会员' })
  assert.equal(ok, true)
  assert.equal(query.page, 2)
  assert.equal(query.per_page, 50)
  assert.equal(query.status, 1)
  assert.equal(query.type, 'vip')
  assert.equal(query.wd, '会员')

  const def = buildGoodsQuery({})
  assert.equal(def.ok, true)
  assert.equal('status' in def.query, false)
  assert.equal('type' in def.query, false)
  assert.equal('wd' in def.query, false)

  assert.equal(buildGoodsQuery({ page: 0 }).ok, false)
  assert.equal(buildGoodsQuery({ status: -1 }).ok, false)
})

test('buildOrdersQuery validates and emits whitelisted keys', () => {
  const { ok, query } = buildOrdersQuery({ status: 0, userId: 7 })
  assert.equal(ok, true)
  assert.equal(query.status, 0)
  assert.equal(query.user_id, 7)
  assert.equal(buildOrdersQuery({ userId: -1 }).ok, false)
})

test('validateGoods validates the goods write body', () => {
  const { ok, body } = validateGoods({ name: ' 会员卡 ', type: 'vip', points: 1000, stock: 5 })
  assert.equal(ok, true)
  assert.equal(body.name, '会员卡')
  assert.equal(body.type, 'vip')
  assert.equal(body.points, 1000)
  assert.equal(body.stock, 5)
  assert.equal(body.status, GOODS_STATUS_ON)

  assert.equal(validateGoods({ name: '', type: 'vip', points: 0, stock: 0 }).ok, false)
  assert.equal(validateGoods({ name: 'x', type: 'bad', points: 0, stock: 0 }).ok, false)
  assert.equal(validateGoods({ name: 'x', type: 'vip', points: -1, stock: 0 }).ok, false)
  assert.equal(validateGoods({ name: 'x', type: 'vip', points: 0, stock: -1 }).ok, false)
})

test('validateDeleteIds validates the ids list', () => {
  assert.equal(validateDeleteIds([1, 2]).ok, true)
  assert.equal(validateDeleteIds([]).ok, false)
  assert.equal(validateDeleteIds([0]).ok, false)
})

test('label helpers degrade unknown/empty', () => {
  assert.equal(goodsTypeLabel('vip'), '会员')
  assert.equal(goodsTypeLabel('unknown'), 'unknown')
  assert.equal(goodsTypeLabel(''), '-')
  assert.equal(goodsStatusLabel(1), '上架')
  assert.equal(orderStatusLabel(0), '待发放')
  assert.equal(orderStatusLabel(99), '未知')
})

test('normalizeGoods/normalizeOrder map rows to view fields', () => {
  const g = normalizeGoods(goodsRow())
  assert.equal(g.name, '测试会员卡')
  assert.equal(g.typeLabel, '会员')
  assert.equal(g.statusLabel, '上架')

  const o = normalizeOrder(orderRow())
  assert.equal(o.goodsName, '测试会员卡')
  assert.equal(o.statusLabel, '待发放')
  assert.equal(o.completedAt, '')
  assert.equal(normalizeOrder(null), null)
})

test('parseListResponse parses the GVA list envelope', () => {
  const res = parseListResponse(listEnvelope([goodsRow()]), normalizeGoods)
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '测试会员卡')

  const denied = parseListResponse({ code: 7, data: {}, msg: '权限不足' }, normalizeGoods)
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
})

test('parseMutationResponse parses success and error envelopes', () => {
  assert.equal(parseMutationResponse({ code: 0, data: { id: 1 }, msg: '成功' }).ok, true)
  const dup = parseMutationResponse({ code: 7, data: { error: 'mall_goods_in_use' }, msg: 'x' })
  assert.equal(dup.ok, false)
  assert.equal(dup.code, 'mall_goods_in_use')
})

test('parseHttpError maps axios rejections', () => {
  assert.equal(parseHttpError({}).code, 'network')
  const forbidden = parseHttpError({ response: { status: 403, data: { code: 7, data: {}, msg: '权限不足' } } })
  assert.equal(forbidden.code, 'forbidden')
})

test('formatErrorTitle composes the alert title', () => {
  assert.equal(formatErrorTitle({ message: '加载失败' }), '加载失败')
  assert.equal(formatErrorTitle(null), '加载失败')
})
