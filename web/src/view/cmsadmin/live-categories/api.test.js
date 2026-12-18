import test from 'node:test'
import assert from 'node:assert/strict'

import {
  fetchCategoryList,
  fetchCategoryDetail,
  createCategory,
  updateCategory,
  deleteCategory
} from './api.js'
import { createListModel } from './listLogic.js'

// Synthetic client — no real request layer, network or backend.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const catItem = (over = {}) => ({
  id: 1,
  name: '央视',
  en: 'cctv',
  pic: '',
  sort: 0,
  status: 1,
  created_at: '2026-12-18 10:00:00',
  updated_at: '2026-12-18 11:00:00',
  ...over
})

const listPage = (items) => ({
  code: 0,
  data: { items, pagination: { page: 1, per_page: 20, total: items.length, total_pages: 1 } },
  msg: '成功'
})

test('fetchCategoryList forwards the wire query {page, per_page} unchanged', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return listPage([catItem()])
  }
  const res = await fetchCategoryList({ page: 2, per_page: 50 }, client)
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '央视')
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/admin/live-categories')
  assert.equal(calls[0].method, 'get')
  assert.deepEqual(calls[0].params, { page: 2, per_page: 50 })
})

test('fetchCategoryList forwards an empty query as empty params (model supplies page/per_page)', async () => {
  const client = async (config) => {
    assert.deepEqual(config.params, {})
    return listPage([])
  }
  const res = await fetchCategoryList({}, client)
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [])
})

test('createListModel → fetchCategoryList wiring keeps a changed page size (P1 regression)', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return listPage([])
  }
  // The page wires fetchPage: fetchCategoryList exactly like index.vue does.
  const model = createListModel({
    fetchPage: (query) => fetchCategoryList(query, client)
  })
  model.setQuery({ page: 1, perPage: 50 })
  await model.load()
  assert.equal(calls.length, 1)
  // The page-size change must reach the wire as per_page=50, not fall back to 20.
  assert.deepEqual(calls[0].params, { page: 1, per_page: 50 })
})

test('fetchCategoryDetail sends GET /admin/live-categories/:id', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk(catItem())
  }
  const res = await fetchCategoryDetail({ id: 7, client })
  assert.equal(res.ok, true)
  assert.equal(res.category.id, 1)
  assert.equal(calls[0].url, '/admin/live-categories/7')
  assert.equal(calls[0].method, 'get')
})

test('createCategory POSTs the strict whitelist payload', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk(catItem({ name: '卫视', en: 'weishi' }))
  }
  const res = await createCategory({
    payload: { name: '卫视', en: 'weishi', pic: '', sort: 0, status: 1 },
    client
  })
  assert.equal(res.ok, true)
  assert.equal(res.category.name, '卫视')
  assert.equal(calls[0].url, '/admin/live-categories')
  assert.equal(calls[0].method, 'post')
  assert.deepEqual(calls[0].data, { name: '卫视', en: 'weishi', pic: '', sort: 0, status: 1 })
})

test('updateCategory PUTs to /admin/live-categories/:id', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk(catItem({ id: 7, name: '地方' }))
  }
  const res = await updateCategory({
    id: 7,
    payload: { name: '地方', en: 'difang', pic: '', sort: 0, status: 0 },
    client
  })
  assert.equal(res.ok, true)
  assert.equal(res.category.id, 7)
  assert.equal(calls[0].url, '/admin/live-categories/7')
  assert.equal(calls[0].method, 'put')
})

test('deleteCategory DELETEs and surfaces the moved channel count', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk({ moved: 3 })
  }
  const res = await deleteCategory({ id: 7, client })
  assert.equal(res.ok, true)
  assert.equal(res.moved, 3)
  assert.equal(calls[0].url, '/admin/live-categories/7')
  assert.equal(calls[0].method, 'delete')
})

test('createCategory maps a 422 validation_failed rejection', async () => {
  const client = async () => {
    const err = new Error('Request failed with status code 422')
    err.response = { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } }
    throw err
  }
  const res = await createCategory({ payload: { name: '   ', en: '', pic: '', sort: 0, status: 1 }, client })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.httpStatus, 422)
})

test('deleteCategory maps a 404 not_found rejection', async () => {
  const client = async () => {
    const err = new Error('not found')
    err.response = { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '请求的资源不存在' } }
    throw err
  }
  const res = await deleteCategory({ id: 999999, client })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'not_found')
})

test('fetchCategoryList maps a 403 forbidden rejection', async () => {
  const client = async () => {
    const err = new Error('forbidden')
    err.response = { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
    throw err
  }
  const res = await fetchCategoryList({ page: 1, per_page: 20 }, client)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
})

test('fetchCategoryList maps a network failure', async () => {
  const client = async () => {
    throw new Error('Network Error')
  }
  const res = await fetchCategoryList({ page: 1, per_page: 20 }, client)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'network')
})

test('createCategory maps a client-thrown non-http error (resolveClient import failure)', async () => {
  const client = async () => {
    throw new Error("Cannot find module '@/utils/request'")
  }
  const res = await createCategory({ payload: { name: '央视', en: '', pic: '', sort: 0, status: 1 }, client })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'network')
})
