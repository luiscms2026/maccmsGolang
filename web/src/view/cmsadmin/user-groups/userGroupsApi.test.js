import test from 'node:test'
import assert from 'node:assert/strict'

import { listUserGroups } from './userGroupsApi.js'
import { ERROR_KIND } from './userGroupsLogic.js'

// 合成 client：不碰真实请求层、网络、后端。

const gvaPage = (items, pagination) => ({ code: 0, data: { items, pagination }, msg: '成功' })

const item = (id) => ({
  id,
  name: `组${id}`,
  status: 1,
  type_rules: [],
  popedom: {},
  points_exempt: false,
  points_day: 0,
  points_week: 0,
  points_month: 0,
  points_year: 0,
  points_free: 0,
  activity_points: {},
  activity_start_at: {},
  activity_end_at: {},
  created_at: '2026-09-13T12:00:00+08:00',
  updated_at: '2026-09-13T12:00:00+08:00'
})

test('listUserGroups：按 v11 契约发送 page/per_page 并归一化成功结果', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaPage([item(1), item(2)], { page: 2, per_page: 20, total: 42, total_pages: 3 })
  }

  const res = await listUserGroups({ page: 2, perPage: 20, client })

  assert.equal(res.ok, true)
  assert.equal(res.items.length, 2)
  assert.equal(res.items[0].id, 1)
  assert.equal(res.items[0].name, '组1')
  assert.equal(res.page, 2)
  assert.equal(res.perPage, 20)
  assert.equal(res.total, 42)
  assert.equal(res.totalPages, 3)

  // 请求参数：url/method/params 契约
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/admin/user-groups')
  assert.equal(calls[0].method, 'get')
  assert.deepEqual(calls[0].params, { page: 2, per_page: 20 })
})

test('listUserGroups：缺省 page/perPage 归一成 1/20', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listUserGroups({ client })
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [])
})

test('listUserGroups：兼容 v11 原生信封', async () => {
  const client = async () => ({
    status: 'ok',
    data: { items: [item(1)], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } },
    trace_id: 't-1'
  })
  const res = await listUserGroups({ client })
  assert.equal(res.ok, true)
  assert.equal(res.items[0].id, 1)
})

test('listUserGroups：403 权限反例 → {ok:false, kind:forbidden}', async () => {
  const client = async () => {
    const err = new Error('Request failed with status code 403')
    err.response = { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
    throw err
  }
  const res = await listUserGroups({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.FORBIDDEN)
  assert.equal(res.code, 'forbidden')
})

test('listUserGroups：401 未登录 → {ok:false, kind:unauthorized}', async () => {
  const client = async () => {
    const err = new Error('Unauthorized')
    err.response = { status: 401, data: { status: 'error', error: 'unauthorized', message: '未登录' } }
    throw err
  }
  const res = await listUserGroups({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.UNAUTHORIZED)
})

test('listUserGroups：网络错误 → {ok:false, kind:network}', async () => {
  const client = async () => {
    throw new Error('Network Error')
  }
  const res = await listUserGroups({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.NETWORK)
})

test('listUserGroups：5xx → {ok:false, kind:server}', async () => {
  const client = async () => {
    const err = new Error('boom')
    err.response = { status: 502, data: { code: 7, data: { error: 'internal_error' }, msg: '内部错误' } }
    throw err
  }
  const res = await listUserGroups({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.SERVER)
})

test('listUserGroups：越界 page/perPage 在发出前回退到契约默认', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listUserGroups({ page: 0, perPage: 9999, client })
  assert.equal(res.ok, true)
})
