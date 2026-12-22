// Local request adapter for /admin/mall/goods + /admin/mall/orders (v11
// app/admin/controller/MallGoods.php + MallOrder.php). Kept inside the mall
// directory because only this page owns the /admin/mall contract; menu/router
// wiring stays with the integrator.

import service from '@/utils/request'
import {
  parseListResponse,
  parseMutationResponse,
  parseHttpError,
  normalizeGoods,
  normalizeOrder
} from './mallLogic.js'

// fetchGoodsList(query) → Promise<normalized goods list result>
export async function fetchGoodsList(query) {
  try {
    const res = await service({
      url: '/admin/mall/goods',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseListResponse(res, normalizeGoods, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// createGoods(body) → Promise<normalized mutation result>
export async function createGoods(body) {
  try {
    const res = await service({
      url: '/admin/mall/goods',
      method: 'post',
      data: body,
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateGoods(id, body) → Promise<normalized mutation result>
export async function updateGoods(id, body) {
  try {
    const res = await service({
      url: `/admin/mall/goods/${id}`,
      method: 'put',
      data: body,
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteGoods(id) → Promise<normalized mutation result>
export async function deleteGoods(id) {
  try {
    const res = await service({
      url: `/admin/mall/goods/${id}`,
      method: 'delete',
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteGoodsBatch(ids) → Promise<normalized mutation result>
export async function deleteGoodsBatch(ids) {
  try {
    const res = await service({
      url: '/admin/mall/goods',
      method: 'delete',
      data: { ids },
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// fetchOrdersList(query) → Promise<normalized orders list result>
export async function fetchOrdersList(query) {
  try {
    const res = await service({
      url: '/admin/mall/orders',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseListResponse(res, normalizeOrder, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
