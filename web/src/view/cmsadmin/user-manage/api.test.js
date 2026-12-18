import test from 'node:test'
import assert from 'node:assert/strict'

import {
  fetchUserDetail,
  updateUserProfile,
  updateUserStatus,
  batchUpdateUserStatus,
  updateUserGroups,
  resetUserPassword,
  deleteUsers
} from './api.js'

// Synthetic client only — no real request layer, network or backend. Each
// adapter function must send the exact contract URL/method/body and normalize
// the GVA envelope (or an axios-style rejection) into the logic-layer shape.

const detailDto = (id = 1) => ({
  id,
  name: 'alice',
  nick_name: 'Alice',
  qq: '10001',
  email: 'alice@example.com',
  phone: '13800000000',
  status: 1,
  group_ids: [2],
  primary_group_id: 2,
  effective_group_ids: [2]
})

const gvaOk = (data) => ({ code: 0, data, msg: '成功' })

const httpError = (status, error, msg) => {
  const err = new Error(`Request failed with status code ${status}`)
  err.response = { status, data: { code: 7, data: { error }, msg } }
  return err
}

test('fetchUserDetail sends GET /admin/users/{id} and normalizes the detail', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk(detailDto(7))
  }
  const res = await fetchUserDetail(7, client)
  assert.equal(res.ok, true)
  assert.equal(res.data.id, 7)
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/admin/users/7')
  assert.equal(calls[0].method, 'get')
  assert.equal(calls[0].donNotShowLoading, true)
})

test('updateUserProfile sends PUT /admin/users/{id} with the payload', async () => {
  const calls = []
  const payload = { name: 'bob', nick_name: 'Bob', qq: '', email: '', phone: '' }
  const client = async (config) => {
    calls.push(config)
    return gvaOk(detailDto(7))
  }
  const res = await updateUserProfile(7, payload, client)
  assert.equal(res.ok, true)
  assert.equal(calls[0].url, '/admin/users/7')
  assert.equal(calls[0].method, 'put')
  assert.deepEqual(calls[0].data, payload)
})

test('updateUserStatus sends PUT /admin/users/{id}/status', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk(detailDto(7))
  }
  const res = await updateUserStatus(7, 2, client)
  assert.equal(res.ok, true)
  assert.equal(calls[0].url, '/admin/users/7/status')
  assert.equal(calls[0].method, 'put')
  assert.deepEqual(calls[0].data, { status: 2 })
})

test('batchUpdateUserStatus sends PUT /admin/users/batch-status', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk({ updated: 2 })
  }
  const res = await batchUpdateUserStatus([1, 2], 2, client)
  assert.equal(res.ok, true)
  assert.deepEqual(res.data, { updated: 2 })
  assert.equal(calls[0].url, '/admin/users/batch-status')
  assert.equal(calls[0].method, 'put')
  assert.deepEqual(calls[0].data, { ids: [1, 2], status: 2 })
})

test('updateUserGroups sends PUT /admin/users/{id}/groups', async () => {
  const calls = []
  const payload = { group_ids: [3], vip_end_at: '2027-01-01 00:00:00' }
  const client = async (config) => {
    calls.push(config)
    return gvaOk(detailDto(7))
  }
  const res = await updateUserGroups(7, payload, client)
  assert.equal(res.ok, true)
  assert.equal(calls[0].url, '/admin/users/7/groups')
  assert.equal(calls[0].method, 'put')
  assert.deepEqual(calls[0].data, payload)
})

test('resetUserPassword sends PUT /admin/users/{id}/password', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk({})
  }
  const res = await resetUserPassword(7, 'abcd1234', client)
  assert.equal(res.ok, true)
  assert.equal(calls[0].url, '/admin/users/7/password')
  assert.equal(calls[0].method, 'put')
  assert.deepEqual(calls[0].data, { new_password: 'abcd1234' })
})

test('deleteUsers sends DELETE /admin/users with {ids}', async () => {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return gvaOk({ deleted: 1 })
  }
  const res = await deleteUsers([7], client)
  assert.equal(res.ok, true)
  assert.deepEqual(res.data, { deleted: 1 })
  assert.equal(calls[0].url, '/admin/users')
  assert.equal(calls[0].method, 'delete')
  assert.deepEqual(calls[0].data, { ids: [7] })
})

test('updateUserGroups surfaces 422 user_vip_end_at_must_future (正例)', async () => {
  const client = async () => {
    throw httpError(422, 'user_vip_end_at_must_future', '包时截止时间必须晚于当前时间')
  }
  const res = await updateUserGroups(7, { group_ids: [3] }, client)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'user_vip_end_at_must_future')
  assert.equal(res.httpStatus, 422)
})

test('fetchUserDetail surfaces 403 as forbidden (反例)', async () => {
  const client = async () => {
    throw httpError(403, 'forbidden', '权限不足')
  }
  const res = await fetchUserDetail(7, client)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
})

test('adapters surface network failures', async () => {
  const client = async () => {
    throw new Error('Network Error')
  }
  const res = await deleteUsers([7], client)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'network')
})
