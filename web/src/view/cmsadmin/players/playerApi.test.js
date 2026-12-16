import test from 'node:test'
import assert from 'node:assert/strict'

import { listPlayers } from './playerApi.js'
import { ERROR_KIND } from './playersLogic.js'

// 合成 client：不碰真实请求层、网络、后端。

const gvaPage = (items, pagination) => ({ code: 0, data: { items, pagination }, msg: '成功' })

const item = (code) => ({ code, name: code.toUpperCase(), show_name: '', status: 1, sort: 0, target: 0, parse_url: '', is_parse: 0, tip: '' })

test('listPlayers：按 v11 契约发送 page/per_page 并归一化成功结果', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaPage([item('a'), item('b')], { page: 2, per_page: 20, total: 42, total_pages: 3 })
  }

  const res = await listPlayers({ page: 2, perPage: 20, client })

  assert.equal(res.ok, true)
  assert.equal(res.items.length, 2)
  assert.equal(res.items[0].code, 'a')
  assert.equal(res.page, 2)
  assert.equal(res.perPage, 20)
  assert.equal(res.total, 42)
  assert.equal(res.totalPages, 3)

  // 请求参数：url/method/params 契约
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/admin/players')
  assert.equal(calls[0].method, 'get')
  assert.deepEqual(calls[0].params, { page: 2, per_page: 20 })
})

test('listPlayers：缺省 page/perPage 归一成 1/20', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listPlayers({ client })
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [])
})

test('listPlayers：兼容 v11 原生信封', async () => {
  const client = async () => ({
    status: 'ok',
    data: { items: [item('x')], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } },
    trace_id: 't-1'
  })
  const res = await listPlayers({ client })
  assert.equal(res.ok, true)
  assert.equal(res.items[0].code, 'x')
})

test('listPlayers：403 权限反例 → {ok:false, kind:forbidden}', async () => {
  const client = async () => {
    const err = new Error('Request failed with status code 403')
    err.response = { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
    throw err
  }
  const res = await listPlayers({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.FORBIDDEN)
  assert.equal(res.code, 'forbidden')
})

test('listPlayers：网络错误 → {ok:false, kind:network}', async () => {
  const client = async () => {
    throw new Error('Network Error')
  }
  const res = await listPlayers({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.NETWORK)
})

test('listPlayers：5xx → {ok:false, kind:server}', async () => {
  const client = async () => {
    const err = new Error('boom')
    err.response = { status: 502, data: { code: 7, data: { error: 'internal_error' }, msg: '内部错误' } }
    throw err
  }
  const res = await listPlayers({ client })
  assert.equal(res.ok, false)
  assert.equal(res.kind, ERROR_KIND.SERVER)
})

test('listPlayers：越界 page/perPage 在发出前回退到契约默认', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, { page: 1, per_page: 20 })
    return gvaPage([], { page: 1, per_page: 20, total: 0, total_pages: 0 })
  }
  const res = await listPlayers({ page: 0, perPage: 9999, client })
  assert.equal(res.ok, true)
})
