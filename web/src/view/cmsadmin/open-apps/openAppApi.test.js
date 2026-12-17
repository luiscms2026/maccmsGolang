import test from 'node:test'
import assert from 'node:assert/strict'

import { listOpenApps } from './openAppApi.js'
import { ERROR_KIND } from './openAppsLogic.js'

// 合成 client：不碰真实请求层、网络、后端。

const gvaPage = (items, pagination) => ({ code: 0, data: { items, pagination }, msg: '成功' })

const item = (id) => ({
  id,
  name: `app-${id}`,
  app_key: '0123456789abcdef0123456789abcdef',
  app_secret: '********',
  status: 1,
  scope: ['content:read'],
  daily_quota: 10000,
  remark: '',
  last_called_at: null,
  created_at: '2026-01-01 00:00:00',
  updated_at: '2026-01-01 00:00:00'
})

test('listOpenApps：按 v11 契约发送 page/per_page/status 并归一化成功结果', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaPage([item(2), item(1)], { page: 2, per_page: 20, total: 42, total_pages: 3 })
  }

  const res = await listOpenApps({ page: 2, perPage: 20, status: 1, client })

  assert.equal(res.ok, true)
  assert.equal(res.items.length, 2)
  assert.equal(res.items[0].id, 2)
  assert.equal(res.items[0].app_secret, '********')
  assert.equal(res.page, 2)
  assert.equal(res.perPage, 20)
  assert.equal(res.total, 42)
  assert.equal(res.totalPages, 3)

  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/admin/open-apps')
  assert.equal(calls[0].method, 'get')
  assert.deepEqual(calls[0].params, { page: 2, per_page: 20, status: 1 })
})

test('listOpenApps：缺省 page/perPage/status 归一成 1/20 且不带 status', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listOpenApps({ client })
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [])
})

test('listOpenApps：兼容 v11 原生信封', async () => {
  const client = async () => ({
    status: 'ok',
    data: { items: [item(1)], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } },
    trace_id: 't-1'
  })
  const res = await listOpenApps({ client })
  assert.equal(res.ok, true)
  assert.equal(res.items[0].id, 1)
})

test('listOpenApps：403 权限反例 → {ok:false, kind:forbidden}', async () => {
  const client = async () => {
    const err = new Error('Request failed with status code 403')
    err.response = { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
    throw err
  }
  const res = await listOpenApps({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.FORBIDDEN)
  assert.equal(res.code, 'forbidden')
})

test('listOpenApps：422 校验反例（未知键/非法 status）→ validation', async () => {
  const client = async () => {
    const err = new Error('Request failed with status code 422')
    err.response = { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } }
    throw err
  }
  const res = await listOpenApps({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.VALIDATION)
  assert.equal(res.code, 'validation_failed')
})

test('listOpenApps：网络错误 → {ok:false, kind:network}', async () => {
  const client = async () => {
    throw new Error('Network Error')
  }
  const res = await listOpenApps({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.NETWORK)
})

test('listOpenApps：5xx → {ok:false, kind:server}', async () => {
  const client = async () => {
    const err = new Error('boom')
    err.response = { status: 502, data: { code: 7, data: { error: 'internal_error' }, msg: '内部错误' } }
    throw err
  }
  const res = await listOpenApps({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.SERVER)
})

test('listOpenApps：越界 page/perPage 在发出前回退到契约默认', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listOpenApps({ page: 0, perPage: 9999, client })
  assert.equal(res.ok, true)
})
