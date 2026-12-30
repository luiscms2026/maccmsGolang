// Local request adapter for GET /admin/orders (v11
// app/admin/controller/Order.php::index, trace V38925, 09-trade.md A8).
// Kept inside the orders directory because only this page owns the
// /admin/orders list contract; menu/router wiring stays with the integrator,
// exactly like the sibling cmsadmin/* slices.
//
// No fake data: every call goes through the existing shared request layer
// (@/utils/request), which resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with an axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here via listLogic.js; errors (401/403/422/network) go through
// parseHttpError.

import service from '@/utils/request'
import { parseGvaListResponse, parseGvaMutationResponse, parseHttpError } from './listLogic.js'

// fetchOrdersList(query) → Promise<normalized list result>
// GET /admin/orders with {page, per_page, status?, pay_type?, user_id?, code?,
// start_date?, end_date?}. The caller owns the view state: on success the
// result is {ok:true, items, pagination}; on failure it is
// {ok:false, code, message, httpStatus}.
export async function fetchOrdersList(query) {
  try {
    const res = await service({
      url: '/admin/orders',
      method: 'get',
      params: query,
      // The page renders its own loading state; keep the global overlay quiet.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteOrders(ids|null) → Promise<normalized mutation result>
// DELETE /admin/orders: ids===null 表示 {all:true}，否则 {ids}。响应
// {deleted:n}。
export async function deleteOrders(ids) {
  try {
    const res = await service({
      url: '/admin/orders',
      method: 'delete',
      data: ids === null ? { all: true } : { ids },
      donNotShowLoading: true
    })
    return parseGvaMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
