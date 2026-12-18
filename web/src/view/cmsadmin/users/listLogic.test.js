import test from 'node:test'
import assert from 'node:assert/strict'

import {
  MAX_PER_PAGE,
  PAGE_MAX,
  STATUS_PENDING,
  STATUS_NORMAL,
  STATUS_BANNED,
  MAX_GROUP_ID,
  USER_LIST_ENDPOINT,
  userFilterFields,
  validateFilterValue,
  normalizeFilters,
  validateQuery,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  statusLabel,
  statusTagType,
  displayGroupIds,
  formatErrorTitle,
  PERMISSION_DENIED_MSG
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/users output
// (GVA {code:0, data:{items,pagination}, msg}, DTO per v11 AdminUserService::
// formatSummary + effective_group_ids), not any real member data.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })
const gvaErr = (error, msg = '失败') => ({ code: 7, data: { error }, msg })

const row = (overrides = {}) => ({
  id: 1,
  name: 'alice',
  nick_name: 'Alice',
  qq: '10001',
  email: 'alice@example.com',
  phone: '13800000000',
  status: STATUS_NORMAL,
  points: 1200,
  points_froze: 0,
  vip_end_at: '2027-01-01 00:00:00',
  pid: 0,
  pid_2: 0,
  pid_3: 0,
  invite_code: 'A1B2C3',
  invite_count: 3,
  login_count: 7,
  login_at: '2026-12-01 10:00:00',
  last_login_at: '2026-11-30 10:00:00',
  created_at: '2026-06-01 10:00:00',
  updated_at: '2026-12-01 10:00:00',
  group_ids: [2, 3],
  effective_group_ids: [2, 3],
  ...overrides
})

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

// ---- filter field set ------------------------------------------------------

test('userFilterFields whitelists exactly the 8 v11 filter keys', () => {
  assert.deepEqual(
    userFilterFields.map((f) => f.key),
    ['name', 'nick_name', 'status', 'group_id', 'vip_end_from', 'vip_end_to', 'created_from', 'created_to']
  )
})

test('validateFilterValue accepts status 0/1/2 and rejects others', () => {
  const field = userFilterFields.find((f) => f.key === 'status')
  assert.deepEqual(validateFilterValue(field, 0), { ok: true, value: 0 })
  assert.deepEqual(validateFilterValue(field, '2'), { ok: true, value: 2 })
  assert.equal(validateFilterValue(field, '').ok, true)
  assert.equal(validateFilterValue(field, null).value, null)
  assert.equal(validateFilterValue(field, 3).ok, false)
  assert.equal(validateFilterValue(field, 'on').ok, false)
})

test('validateFilterValue accepts group_id 1..65535 and rejects 0/out-of-range', () => {
  const field = userFilterFields.find((f) => f.key === 'group_id')
  assert.deepEqual(validateFilterValue(field, 1), { ok: true, value: 1 })
  assert.deepEqual(validateFilterValue(field, MAX_GROUP_ID), { ok: true, value: 65535 })
  assert.equal(validateFilterValue(field, 0).ok, false)
  assert.equal(validateFilterValue(field, 65536).ok, false)
  assert.equal(validateFilterValue(field, 'x').ok, false)
})

// ---- query building --------------------------------------------------------

test('buildQuery defaults page/per_page and omits empty filters', () => {
  assert.deepEqual(buildQuery(), {
    ok: true,
    query: { page: 1, per_page: 20 },
    errors: []
  })
  assert.deepEqual(
    buildQuery({ filters: { name: '  ', nick_name: '', status: '', group_id: '' } }),
    { ok: true, query: { page: 1, per_page: 20 }, errors: [] }
  )
})

test('buildQuery trims name/nick_name and normalizes status/group_id', () => {
  assert.deepEqual(
    buildQuery({
      page: 3,
      perPage: 50,
      filters: { name: '  alice ', nick_name: '  Ali ', status: '2', group_id: '5' }
    }),
    { ok: true, query: { page: 3, per_page: 50, name: 'alice', nick_name: 'Ali', status: 2, group_id: 5 }, errors: [] }
  )
})

test('buildQuery rejects invalid status/group_id as a validation error, not silent drop', () => {
  assert.equal(buildQuery({ filters: { status: '3' } }).ok, false)
  assert.equal(buildQuery({ filters: { group_id: 65536 } }).ok, false)
  assert.equal(buildQuery({ filters: { group_id: 'x' } }).ok, false)
})

test('buildQuery rejects unknown filter keys (server would 422)', () => {
  const res = buildQuery({ filters: { hacker: '1' } })
  assert.equal(res.ok, false)
  assert.equal(res.errors[0].field, 'hacker')
})

test('buildQuery clamps pagination to the v11 Pagination bounds', () => {
  // per_page > 100 → invalid; page 0 → invalid.
  assert.equal(buildQuery({ perPage: 101 }).ok, false)
  assert.equal(buildQuery({ page: 0 }).ok, false)
  assert.equal(buildQuery({ perPage: MAX_PER_PAGE }).ok, true)
  assert.equal(buildQuery({ page: PAGE_MAX }).ok, true)
})

test('normalizeFilters validates a draft and rejects unknown keys', () => {
  assert.deepEqual(normalizeFilters({ name: ' a ', status: '1', hacker: 1 }), {
    filters: { name: 'a', status: 1 },
    errors: [{ field: 'hacker', message: '未知筛选字段: hacker' }]
  })
})

test('validateQuery validates raw query string values', () => {
  assert.deepEqual(validateQuery({ page: '1', per_page: '20', status: '1' }), { ok: true, errors: [] })
  assert.equal(validateQuery({ per_page: '101' }).ok, false)
  assert.equal(validateQuery({ unknown: '1' }).ok, false)
})

test('buildQuery forwards date-range filter keys when non-empty', () => {
  const res = buildQuery({
    filters: {
      vip_end_from: ' 2027-01-01 ',
      vip_end_to: '2027-12-31',
      created_from: '2026-01-01',
      created_to: '2026-12-31'
    }
  })
  assert.deepEqual(res, {
    ok: true,
    query: {
      page: 1,
      per_page: 20,
      vip_end_from: '2027-01-01',
      vip_end_to: '2027-12-31',
      created_from: '2026-01-01',
      created_to: '2026-12-31'
    },
    errors: []
  })
})

// ---- response parsing (the P1 contract: {items, pagination}) -----------------

test('parseListData accepts {items, pagination} and normalizes pagination numbers', () => {
  const out = parseListData({ items: [row()], pagination: { page: '2', per_page: '50', total: '42', total_pages: '1' } })
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 1)
  assert.deepEqual(out.pagination, { page: 2, per_page: 50, total: 42, total_pages: 1 })
})

test('parseListData is strict: missing items/pagination are invalid, not empty success', () => {
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
  assert.equal(parseListData({ items: [] }).ok, false) // missing pagination
  assert.equal(parseListData(null).ok, false)
})

test('parseListData rejects the legacy {list, total} shape (P1 regression lock)', () => {
  // The wrong shape must surface as invalid_response, never silently degrade to
  // an empty list with total 0 — the historical P1 contract bug.
  const out = parseListData({ list: [row()], total: 5 })
  assert.equal(out.ok, false)
  assert.equal(out.code, 'invalid_response')
})

test('parseGvaListResponse maps a success envelope to items + pagination', () => {
  const out = parseGvaListResponse(gvaPage([row(), row({ id: 2, name: 'bob', status: STATUS_PENDING })], { page: 1, per_page: 20, total: 42, total_pages: 3 }))
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 2)
  assert.equal(out.pagination.total, 42)
})

test('parseGvaListResponse treats a code 7 envelope as failure with its machine code', () => {
  const out = parseGvaListResponse(gvaErr('validation_failed', '参数校验失败'))
  assert.deepEqual(out, { ok: false, code: 'validation_failed', message: '参数校验失败', httpStatus: 200 })
})

test('parseGvaListResponse classifies the Casbin denial message as forbidden', () => {
  const out = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  assert.equal(out.ok, false)
  assert.equal(out.code, 'forbidden')
})

test('parseHttpError maps 401/403/422 and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' } } } }).code, 'forbidden')
  assert.equal(parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未授权' } } }).code, 'unauthorized')
  assert.equal(parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' } } } }).code, 'validation_failed')
  assert.equal(parseHttpError({ message: 'network' }).code, 'network')
})

// ---- state machine ----------------------------------------------------------

test('createListModel drives loading → success and surfaces rows', async () => {
  const state = {}
  const model = createListModel({
    state,
    fetchPage: async () => parseGvaListResponse(gvaPage([row()]))
  })
  const p = model.load()
  assert.equal(state.phase, 'loading')
  await p
  assert.equal(state.phase, 'success')
  assert.equal(state.items.length, 1)
  assert.equal(state.pagination.total, 1)
})

test('createListModel surfaces empty phase on an empty result set', async () => {
  const state = {}
  const model = createListModel({
    state,
    fetchPage: async () => parseGvaListResponse(gvaPage([]))
  })
  await model.load()
  assert.equal(state.phase, 'empty')
})

test('createListModel surfaces forbidden on a 403 rejection', async () => {
  const state = {}
  const model = createListModel({
    state,
    fetchPage: async () => parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' } } } })
  })
  await model.load()
  assert.equal(state.phase, 'forbidden')
  assert.equal(state.error.code, 'forbidden')
})

test('createListModel surfaces error on a non-permission failure', async () => {
  const state = {}
  const model = createListModel({
    state,
    fetchPage: async () => ({ ok: false, code: 'internal_error', message: '服务异常', httpStatus: 500 })
  })
  await model.load()
  assert.equal(state.phase, 'error')
})

test('createListModel rejects a local invalid query before fetching', async () => {
  const state = {}
  let called = false
  const model = createListModel({
    state,
    fetchPage: async () => {
      called = true
      return gvaPage([])
    }
  })
  model.setQuery({ filters: { group_id: 99999 } })
  await model.load()
  assert.equal(state.phase, 'error')
  assert.equal(state.error.code, 'validation_failed')
  assert.equal(called, false)
})

// ---- display helpers --------------------------------------------------------

test('statusLabel maps 0/1/2 to 待激活/正常/封禁 and passes through unknown', () => {
  assert.equal(statusLabel(0), '待激活')
  assert.equal(statusLabel('1'), '正常')
  assert.equal(statusLabel(2), '封禁')
  assert.equal(statusLabel(3), '3')
  assert.equal(statusLabel(undefined), 'undefined')
})

test('statusTagType maps status to el-tag types', () => {
  assert.equal(statusTagType(STATUS_NORMAL), 'success')
  assert.equal(statusTagType(STATUS_BANNED), 'danger')
  assert.equal(statusTagType(STATUS_PENDING), 'warning')
  assert.equal(statusTagType(99), 'info')
})

test('displayGroupIds uses effective_group_ids ?? group_ids (nullish, not empty fallback)', () => {
  // effective present → authoritative (even empty array does NOT fall back).
  assert.deepEqual(displayGroupIds(row({ effective_group_ids: [3], group_ids: [2, 3] })), [3])
  assert.deepEqual(displayGroupIds(row({ effective_group_ids: [], group_ids: [2, 3] })), [])
  // effective missing/null → fall back to raw group_ids.
  assert.deepEqual(displayGroupIds(row({ effective_group_ids: null, group_ids: [2, 3] })), [2, 3])
  assert.deepEqual(displayGroupIds(row({ effective_group_ids: undefined })), [2, 3])
  assert.deepEqual(displayGroupIds(null), [])
})

test('formatErrorTitle falls back to a default', () => {
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
})

test('USER_LIST_ENDPOINT points at the member list route', () => {
  assert.equal(USER_LIST_ENDPOINT, '/admin/users')
})
