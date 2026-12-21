import test from 'node:test'
import assert from 'node:assert/strict'

import {
  ACTOR_LIST_ENDPOINT,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  PIC_OPTIONS,
  actorFilterFields,
  buildQuery,
  validateQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  statusLabel
} from './listLogic.js'

const sampleItem = {
  id: 1,
  type_id: 3,
  type_id_1: 0,
  name: '张三',
  en: 'Zhang San',
  status: 1,
  level: 3,
  is_locked: 0,
  pic: '',
  hits: 42,
  hits_day: 1,
  hits_week: 2,
  hits_month: 3,
  updated_at: '2026-09-10 12:00:00',
  recycled_at: null
}

test('ACTOR_LIST_ENDPOINT 与契约一致', () => {
  assert.equal(ACTOR_LIST_ENDPOINT, '/admin/actors')
})

test('默认查询参数 page/per_page', () => {
  assert.deepEqual(buildQuery({}), {
    ok: true,
    query: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE },
    errors: []
  })
})

test('透传合法筛选键（wd trim、recycle 归一化为 1/0）', () => {
  const r = buildQuery({
    page: 2,
    perPage: 50,
    filters: { type_id: 3, status: 1, level: 5, pic: 'empty', wd: '  张三  ', recycle: 1 }
  })
  assert.equal(r.ok, true)
  assert.deepEqual(r.query, {
    page: 2,
    per_page: 50,
    type_id: 3,
    status: 1,
    level: 5,
    pic: 'empty',
    wd: '张三',
    recycle: '1'
  })
})

test('status=0 与 recycle=false 是有效值，不被丢弃', () => {
  assert.equal(buildQuery({ filters: { status: 0 } }).query.status, 0)
  assert.equal(buildQuery({ filters: { recycle: false } }).query.recycle, '0')
})

test('未知筛选键 → 422 错误', () => {
  const r = buildQuery({ filters: { foo: 'bar' } })
  assert.equal(r.ok, false)
  assert.equal(r.errors[0].field, 'foo')
})

test('type_id 越界 → 错误（0 或 65536）', () => {
  assert.equal(buildQuery({ filters: { type_id: 0 } }).ok, false)
  assert.equal(buildQuery({ filters: { type_id: 65536 } }).ok, false)
  assert.equal(buildQuery({ filters: { type_id: 65535 } }).ok, true)
})

test('pic 接受 empty/external/sync_failed 三个 v11 取值', () => {
  assert.deepEqual(PIC_OPTIONS, ['empty', 'external', 'sync_failed'])
  assert.equal(buildQuery({ filters: { pic: 'empty' } }).ok, true)
  assert.equal(buildQuery({ filters: { pic: 'external' } }).ok, true)
  assert.equal(buildQuery({ filters: { pic: 'sync_failed' } }).ok, true)
  assert.equal(buildQuery({ filters: { pic: 'bogus' } }).ok, false)
})

test('recycle 非法值 → 错误', () => {
  assert.equal(buildQuery({ filters: { recycle: 2 } }).ok, false)
})

test('validateQuery 未知键报错', () => {
  assert.equal(validateQuery({ order: 'id' }).ok, false)
})

test('parseListData 解析 items + pagination', () => {
  const r = parseListData({
    items: [sampleItem],
    pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
  })
  assert.equal(r.ok, true)
  assert.equal(r.items[0].name, '张三')
  assert.deepEqual(r.pagination, { page: 1, per_page: 20, total: 1, total_pages: 1 })
})

test('parseListData 缺 items/pagination → invalid_response', () => {
  assert.equal(parseListData({}).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
})

test('parseGvaListResponse 解析 GVA 信封成功与错误', () => {
  const ok = parseGvaListResponse({
    code: 0,
    data: { items: [sampleItem], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } },
    msg: '成功'
  })
  assert.equal(ok.ok, true)
  assert.equal(ok.items.length, 1)

  const err = parseGvaListResponse({ code: 7, data: { error: 'forbidden' }, msg: '权限不足' })
  assert.equal(err.ok, false)
  assert.equal(err.code, 'forbidden')
})

test('parseGvaListResponse 权限不足 msg → forbidden', () => {
  const r = parseGvaListResponse({ code: 7, data: {}, msg: '权限不足' })
  assert.equal(r.code, 'forbidden')
})

test('parseHttpError 映射 401/403/422', () => {
  assert.equal(parseHttpError({ response: { status: 403, data: null } }).code, 'forbidden')
  assert.equal(parseHttpError({ response: { status: 422, data: null } }).code, 'validation_failed')
  assert.equal(
    parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }).code,
    'forbidden'
  )
  assert.equal(parseHttpError(new Error('Network Error')).code, 'network')
})

test('createListModel 驱动 loading/empty/forbidden 状态', async () => {
  const state = {}
  const model = createListModel({
    fetchPage: async () => ({
      ok: true,
      items: [],
      pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 }
    }),
    state
  })
  model.setQuery({ page: 1, filters: {} })
  await model.load()
  assert.equal(state.phase, 'empty')

  const forbidden = createListModel({
    fetchPage: async () => ({ ok: false, code: 'forbidden', message: '权限不足', httpStatus: 403 })
  })
  forbidden.setQuery({ page: 1, filters: {} })
  await forbidden.load()
  assert.equal(forbidden.state.phase, 'forbidden')
})

test('statusLabel 映射 0/1', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '禁用')
})

test('actorFilterFields 与契约白名单一致', () => {
  assert.deepEqual(
    actorFilterFields.map((f) => f.key),
    ['type_id', 'status', 'level', 'pic', 'wd', 'recycle']
  )
})
