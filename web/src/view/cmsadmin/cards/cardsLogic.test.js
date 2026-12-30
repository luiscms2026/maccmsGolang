import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  BATCH_COUNT_MAX,
  CHARSETS,
  buildQuery,
  validateBatch,
  validateDeleteIds,
  useStatusLabel,
  saleStatusLabel,
  normalizeCard,
  parseListResponse,
  parseMutationResponse,
  parseHttpError,
  formatErrorTitle
} from './cardsLogic.js'

const cardRow = (overrides = {}) => ({
  id: 1,
  no: 'A1B2C3D4',
  money: '10',
  points: 1000,
  use_status: 0,
  sale_status: 0,
  user_id: 0,
  used_at: '',
  created_at: '2026-12-17 10:00:00',
  ...overrides
})

const listEnvelope = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) => ({
  code: 0,
  data: { items, pagination },
  msg: '成功'
})

test('constants match the v11 contract', () => {
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(BATCH_COUNT_MAX, 1000)
  assert.deepEqual(CHARSETS, ['mixed', 'letter', 'number'])
})

test('buildQuery validates and emits whitelisted keys', () => {
  const { ok, query } = buildQuery({ saleStatus: 0, useStatus: 1, userId: 7, wd: 'AB' })
  assert.equal(ok, true)
  assert.equal(query.sale_status, 0)
  assert.equal(query.use_status, 1)
  assert.equal(query.user_id, 7)
  assert.equal(query.wd, 'AB')

  const def = buildQuery({})
  assert.equal(def.ok, true)
  assert.equal('sale_status' in def.query, false)

  assert.equal(buildQuery({ saleStatus: -1 }).ok, false)
})

test('validateBatch validates the batch-create body', () => {
  const { ok, body } = validateBatch({ count: 10, money: 5, points: 100, noCharset: 'letter', pwdCharset: 'number' })
  assert.equal(ok, true)
  assert.equal(body.count, 10)
  assert.equal(body.money, '5')
  assert.equal(body.points, 100)
  assert.equal(body.no_charset, 'letter')
  assert.equal(body.pwd_charset, 'number')
  assert.equal(body.format, 'json')

  assert.equal(validateBatch({ count: 0, money: 0, points: 0 }).ok, false)
  assert.equal(validateBatch({ count: BATCH_COUNT_MAX + 1, money: 0, points: 0 }).ok, false)
  assert.equal(validateBatch({ count: 1, money: -1, points: 0 }).ok, false)
  assert.equal(validateBatch({ count: 1, money: 0, points: -1 }).ok, false)
})

test('validateDeleteIds validates the ids list', () => {
  assert.equal(validateDeleteIds([1, 2]).ok, true)
  assert.equal(validateDeleteIds([]).ok, false)
  assert.equal(validateDeleteIds([0]).ok, false)
})

test('label helpers degrade unknown/empty', () => {
  assert.equal(useStatusLabel(0), '未使用')
  assert.equal(useStatusLabel(1), '已使用')
  assert.equal(saleStatusLabel(0), '未售出')
  assert.equal(saleStatusLabel(1), '已售出')
  assert.equal(useStatusLabel(99), '未知')
})

test('normalizeCard maps a row to view fields', () => {
  const c = normalizeCard(cardRow())
  assert.equal(c.no, 'A1B2C3D4')
  assert.equal(c.useStatusLabel, '未使用')
  assert.equal(c.saleStatusLabel, '未售出')
  assert.equal(c.usedAt, '')
  assert.equal(normalizeCard(null), null)
})

test('parseListResponse parses the GVA list envelope', () => {
  const res = parseListResponse(listEnvelope([cardRow()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].no, 'A1B2C3D4')

  const denied = parseListResponse({ code: 7, data: {}, msg: '权限不足' })
  assert.equal(denied.ok, false)
  assert.equal(denied.code, 'forbidden')
})

test('parseMutationResponse parses success and error envelopes', () => {
  assert.equal(parseMutationResponse({ code: 0, data: { items: [] }, msg: '成功' }).ok, true)
  const err = parseMutationResponse({ code: 7, data: { error: 'validation_failed' }, msg: 'x' })
  assert.equal(err.ok, false)
  assert.equal(err.code, 'validation_failed')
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
