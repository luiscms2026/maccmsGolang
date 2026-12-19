import test from 'node:test'
import assert from 'node:assert/strict'

import {
  fetchCouponList,
  createCoupon,
  updateCoupon,
  deleteCoupon,
  deleteManyCoupons
} from './api.js'

// 合成数据 + 注入 fake client：不碰 @/utils/request（惰性 import，未注入时才解析）。
// 每个用例记录 client 收到的 {url, method, params, data}，校验请求形状与响应归一。

function recordingClient(response) {
  const calls = []
  const client = async (config) => {
    calls.push(config)
    return response
  }
  client.calls = calls
  return client
}

function rejectClient(status, body) {
  return async () => {
    const err = new Error('request failed')
    err.response = { status, data: body }
    throw err
  }
}

test('fetchCouponList：GET /admin/coupons 且筛选/分页经 buildCouponsQuery 序列化', async () => {
  const res = {
    code: 0,
    data: {
      items: [{ id: 3, name: '满减券', type: 'amount', value: '10.00', min_price: '50.00', scene: 'all', total: 100, received: 0, used: 0, per_user: 1, status: 1 }],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
    },
    msg: '成功'
  }
  const client = recordingClient(res)
  const out = await fetchCouponList({
    page: 1,
    perPage: 20,
    status: 1,
    scene: 'vip',
    type: 'amount',
    validity: 'active',
    wd: '满减',
    client
  })
  assert.equal(out.ok, true)
  assert.equal(out.items.length, 1)
  assert.equal(out.total, 1)
  assert.equal(out.page, 1)
  assert.equal(out.perPage, 20)

  assert.equal(client.calls.length, 1)
  assert.equal(client.calls[0].url, '/admin/coupons')
  assert.equal(client.calls[0].method, 'get')
  assert.deepEqual(client.calls[0].params, {
    page: 1,
    per_page: 20,
    status: 1,
    scene: 'vip',
    type: 'amount',
    validity: 'active',
    wd: '满减'
  })
})

test('fetchCouponList：列表失败分类（403 → forbidden）', async () => {
  const client = rejectClient(403, { code: 7, data: { error: 'forbidden' }, msg: '权限不足' })
  const out = await fetchCouponList({ client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'forbidden')
  assert.equal(out.code, 'forbidden')
  assert.equal(out.httpStatus, 403)
})

test('createCoupon：POST /admin/coupons 载荷直传且 201 单行归一', async () => {
  const res = {
    code: 0,
    data: {
      id: 8,
      name: '满50减10',
      type: 'amount',
      value: '10.00',
      min_price: '50.00',
      scene: 'all',
      target: null,
      total: 0,
      received: 0,
      used: 0,
      per_user: 1,
      start_at: null,
      end_at: null,
      status: 1,
      created_at: '2026-12-20 00:00:00'
    },
    msg: '成功'
  }
  const client = recordingClient(res)
  const payload = { name: '满50减10', type: 'amount', value: '10.00', min_price: '50.00', scene: 'all', target: null, total: 0, status: 1 }
  const out = await createCoupon({ payload, client })
  assert.equal(out.ok, true)
  assert.equal(out.item.id, 8)
  assert.equal(out.item.name, '满50减10')
  assert.equal(client.calls[0].url, '/admin/coupons')
  assert.equal(client.calls[0].method, 'post')
  assert.deepEqual(client.calls[0].data, payload)
})

test('createCoupon：422 validation_failed 分类', async () => {
  const client = rejectClient(422, { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' })
  const out = await createCoupon({ payload: { name: 'x' }, client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'validation')
  assert.equal(out.code, 'validation_failed')
  assert.equal(out.httpStatus, 422)
})

test('updateCoupon：PUT /admin/coupons/:id 整体替换', async () => {
  const res = { code: 0, data: { id: 7, name: '改名券', type: 'discount', value: '0.8' }, msg: '成功' }
  const client = recordingClient(res)
  const payload = { name: '改名券', type: 'discount', value: '0.8', min_price: '0.00', scene: 'all', target: null, total: 0, status: 1 }
  const out = await updateCoupon({ id: 7, payload, client })
  assert.equal(out.ok, true)
  assert.equal(out.item.id, 7)
  assert.equal(client.calls[0].url, '/admin/coupons/7')
  assert.equal(client.calls[0].method, 'put')
  assert.deepEqual(client.calls[0].data, payload)
})

test('updateCoupon：404 not_found 分类', async () => {
  const client = rejectClient(404, { code: 7, data: { error: 'not_found' }, msg: '优惠券不存在' })
  const out = await updateCoupon({ id: 99, payload: { name: 'x', type: 'amount', value: '1' }, client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'not_found')
  assert.equal(out.code, 'not_found')
  assert.equal(out.httpStatus, 404)
})

test('deleteCoupon：DELETE /admin/coupons/:id 成功返回 {ok:true}', async () => {
  const client = recordingClient({ code: 0, data: {}, msg: '成功' })
  const out = await deleteCoupon({ id: 7, client })
  assert.deepEqual(out, { ok: true })
  assert.equal(client.calls[0].url, '/admin/coupons/7')
  assert.equal(client.calls[0].method, 'delete')
})

test('deleteCoupon：422 coupon_in_use（被引用删除拒绝）分类', async () => {
  const client = rejectClient(422, { code: 7, data: { error: 'coupon_in_use' }, msg: '该优惠券仍被领取记录引用，无法删除' })
  const out = await deleteCoupon({ id: 7, client })
  assert.equal(out.ok, false)
  assert.equal(out.code, 'coupon_in_use')
  assert.equal(out.httpStatus, 422)
})

test('deleteManyCoupons：DELETE /admin/coupons body {ids} 且解析 deleted 计数', async () => {
  const res = { code: 0, data: { deleted: 2 }, msg: '成功' }
  const client = recordingClient(res)
  const out = await deleteManyCoupons({ ids: [1, 2, 3], client })
  assert.equal(out.ok, true)
  assert.equal(out.deleted, 2)
  assert.equal(client.calls[0].url, '/admin/coupons')
  assert.equal(client.calls[0].method, 'delete')
  assert.deepEqual(client.calls[0].data, { ids: [1, 2, 3] })
})

test('deleteManyCoupons：422 validation_failed 分类', async () => {
  const client = rejectClient(422, { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' })
  const out = await deleteManyCoupons({ ids: [0], client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'validation')
  assert.equal(out.httpStatus, 422)
})

test('fetchCouponList：HTTP 200 但 code!==0 的业务错误信封判为失败（P2 修复）', async () => {
  const client = recordingClient({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' })
  const out = await fetchCouponList({ client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'validation')
  assert.equal(out.code, 'validation_failed')
  assert.equal(out.httpStatus, 422)
})

test('createCoupon：HTTP 200 但 code!==0 的 not_found 信封判为失败（P2 修复）', async () => {
  const client = recordingClient({ code: 7, data: { error: 'not_found' }, msg: '优惠券不存在' })
  const out = await createCoupon({ payload: { name: 'x', type: 'amount', value: '1' }, client })
  assert.equal(out.ok, false)
  assert.equal(out.kind, 'not_found')
  assert.equal(out.code, 'not_found')
  assert.equal(out.httpStatus, 404)
})
