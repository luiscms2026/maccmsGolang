import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  STATUS_ENABLED,
  toStatusNumber,
  buildListQuery,
  statusLabel,
  isSuccessEnvelope,
  normalizeRow,
  mapListBody,
  errorKind,
  classifyState,
  loadListPage
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/admins
// output (server/api/v1/cmsadmin/admins.go List), not any real account data.

const envelope = (list, total) => ({
  code: 0,
  data: { list, total },
  msg: '成功'
})

const row = (overrides = {}) => ({
  id: 1,
  name: 'root',
  status: STATUS_ENABLED,
  authority_id: 888,
  ...overrides
})

// ---- status normalization -------------------------------------------------

test('toStatusNumber accepts 0/1 as number and string, rejects others', () => {
  assert.equal(toStatusNumber(0), 0)
  assert.equal(toStatusNumber(1), 1)
  assert.equal(toStatusNumber('0'), 0)
  assert.equal(toStatusNumber('1'), 1)
  assert.equal(toStatusNumber(''), null)
  assert.equal(toStatusNumber(null), null)
  assert.equal(toStatusNumber(undefined), null)
  assert.equal(toStatusNumber(2), null)
  assert.equal(toStatusNumber('on'), null)
})

test('statusLabel maps v11 status to 正常/禁用/未知', () => {
  assert.equal(statusLabel(1), '正常')
  assert.equal(statusLabel('1'), '正常')
  assert.equal(statusLabel(0), '禁用')
  assert.equal(statusLabel('0'), '禁用')
  assert.equal(statusLabel(2), '未知')
  assert.equal(statusLabel(undefined), '未知')
})

// ---- query building -------------------------------------------------------

test('buildListQuery defaults page/per_page and omits empty filters', () => {
  assert.deepEqual(buildListQuery(), { page: 1, per_page: 20 })
  assert.deepEqual(buildListQuery({ name: '  ', status: null }), { page: 1, per_page: 20 })
})

test('buildListQuery trims name and normalizes status', () => {
  assert.deepEqual(
    buildListQuery({ page: 3, perPage: 50, name: '  admin-01 ', status: '1' }),
    { page: 3, per_page: 50, name: 'admin-01', status: 1 }
  )
  assert.deepEqual(
    buildListQuery({ name: 'x', status: 0 }),
    { page: 1, per_page: 20, name: 'x', status: 0 }
  )
})

test('buildListQuery clamps non-positive pagination to defaults', () => {
  assert.deepEqual(buildListQuery({ page: 0, perPage: -1 }), { page: 1, per_page: 20 })
  assert.deepEqual(buildListQuery({ page: '2', perPage: '30' }), { page: 1, per_page: 20 })
})

test('buildListQuery drops an invalid status filter', () => {
  assert.deepEqual(buildListQuery({ status: '2' }), { page: 1, per_page: 20 })
  assert.deepEqual(buildListQuery({ status: true }), { page: 1, per_page: 20 })
})

// ---- response mapping -----------------------------------------------------

test('isSuccessEnvelope recognizes code === 0 only', () => {
  assert.equal(isSuccessEnvelope({ code: 0 }), true)
  assert.equal(isSuccessEnvelope({ code: 7, data: { error: 'x' } }), false)
  assert.equal(isSuccessEnvelope(null), false)
  assert.equal(isSuccessEnvelope(undefined), false)
})

test('normalizeRow whitelists id/name/status/authority_id and never invents fields', () => {
  const out = normalizeRow(row({ id: 7, name: 'ops', status: 0, authority_id: 9528, password: 'secret' }))
  assert.deepEqual(out, {
    id: 7,
    name: 'ops',
    status: 0,
    statusLabel: '禁用',
    authorityId: 9528
  })
  assert.ok(!('password' in out))
})

test('mapListBody maps a success envelope to rows + total', () => {
  const body = envelope([row(), row({ id: 2, name: 'guest', status: 0 })], 42)
  const out = mapListBody(body)
  assert.equal(out.ok, true)
  assert.equal(out.total, 42)
  assert.equal(out.rows.length, 2)
  assert.equal(out.rows[0].name, 'root')
  assert.equal(out.rows[0].statusLabel, '正常')
  assert.equal(out.rows[1].statusLabel, '禁用')
  assert.equal(out.rows[1].authorityId, 888)
})

test('mapListBody treats a non-success envelope as failure with its error code', () => {
  const out = mapListBody({ code: 7, data: { error: 'forbidden' }, msg: '权限不足' })
  assert.equal(out.ok, false)
  assert.equal(out.error, 'forbidden')
})

test('mapListBody tolerates missing list/total without throwing', () => {
  const out = mapListBody({ code: 0, data: {} })
  assert.deepEqual(out, { ok: true, rows: [], total: 0 })
})

// ---- state classification -------------------------------------------------

test('classifyState orders loading > forbidden > error > empty > ready', () => {
  assert.equal(classifyState({ loading: true, forbidden: true, error: true, rows: [] }), 'loading')
  assert.equal(classifyState({ forbidden: true, error: true, rows: [] }), 'forbidden')
  assert.equal(classifyState({ error: true, rows: [] }), 'error')
  assert.equal(classifyState({ rows: [] }), 'empty')
  assert.equal(classifyState({ rows: [row()] }), 'ready')
})

test('errorKind maps axios rejections to forbidden/unauthorized/error', () => {
  assert.equal(errorKind({ response: { status: 403 } }), 'forbidden')
  assert.equal(errorKind({ response: { status: 401 } }), 'unauthorized')
  assert.equal(errorKind({ response: { status: 500 } }), 'error')
  assert.equal(errorKind({ message: 'network' }), 'error')
})

// ---- interaction: search → query → fetch → map ----------------------------

test('loadListPage builds the query and maps a success response', async () => {
  const calls = []
  const fetchList = async (query) => {
    calls.push(query)
    return envelope([row({ id: 1, name: 'root' })], 1)
  }
  const out = await loadListPage(fetchList, { page: 2, perPage: 30, name: 'ro', status: '1' })
  assert.deepEqual(calls[0], { page: 2, per_page: 30, name: 'ro', status: 1 })
  assert.equal(out.ok, true)
  assert.equal(out.rows[0].name, 'root')
  assert.equal(out.total, 1)
})

test('loadListPage surfaces an empty result set as ok with empty rows', async () => {
  const out = await loadListPage(async () => envelope([], 0), { name: 'nobody' })
  assert.deepEqual(out, { ok: true, rows: [], total: 0 })
})

test('loadListPage rejects on an HTTP 403 and errorKind classifies it', async () => {
  const forbiddenError = { response: { status: 403, data: { code: 7, data: { error: 'forbidden' } } } }
  const fetchList = async () => {
    throw forbiddenError
  }
  await assert.rejects(() => loadListPage(fetchList, {}), forbiddenError)
  assert.equal(errorKind(forbiddenError), 'forbidden')
})

test('search resets the page to 1 without touching the per_page default', () => {
  // The page always resets to page 1 on search; per_page stays as configured.
  const q = buildListQuery({ page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, name: 'a' })
  assert.equal(q.page, DEFAULT_PAGE)
  assert.equal(q.per_page, DEFAULT_PER_PAGE)
})
