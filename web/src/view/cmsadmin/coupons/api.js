// D18 优惠券后台 CRUD 本地请求适配器（/admin/coupons* 五路由）。
//
// 只在这里发请求（复用既有请求层 @/utils/request 的 axios 实例 service），页面
// index.vue 不直接接触请求细节。返回归一化结果，便于测试与状态机驱动。
//
//   - 列表：{ ok: true, items, page, perPage, total, totalPages }
//   - 单行：{ ok: true, item }
//   - 批量删除：{ ok: true, deleted }
//   - 失败：{ ok: false, kind, code, message, httpStatus }
//
// 无伪造数据：所有调用永远通过注入的 client（默认既有请求层）取数；测试注入
// 合成 client，生产接线由整合人把 /admin/coupons 路由挂到真实后端。
//
// 请求层用惰性 import：node --test 只解析本模块与 couponsLogic.js（无 @/ 别名），
// 生产路径首次真实调用时才解析 @/utils/request。
import {
  buildCouponsQuery,
  unwrapData,
  normalizeCoupons,
  normalizeCouponItem,
  classifyError,
  ERROR_KIND
} from './couponsLogic.js'

let defaultClient

async function resolveClient(client) {
  if (client) return client
  if (!defaultClient) {
    const mod = await import('@/utils/request')
    defaultClient = mod.default
  }
  return defaultClient
}

// errorFromEnvelope 把 GVA 业务错误信封（HTTP 2xx 但 code!==0）显式判为失败。
// 既有请求层对 code!==0 的 2xx 响应只弹错误提示、不抛异常，仍返回信封，因此这里
// 主动检查，避免把业务错误（如整合层以 200 返回 code:7）当归一空列表/成功。当前
// couponadmin handler 均用 HTTP 4xx/5xx，此分支为防御性对齐（P2 修复）。
function errorFromEnvelope(res) {
  if (!res || typeof res !== 'object') return null
  if (typeof res.code !== 'number' || res.code === 0) return null
  const data = res.data && typeof res.data === 'object' ? res.data : {}
  const machineCode = typeof data.error === 'string' ? data.error : ''
  let kind = ERROR_KIND.SERVER
  let httpStatus = 200
  if (machineCode === 'validation_failed' || machineCode === 'coupon_in_use') {
    kind = ERROR_KIND.VALIDATION
    httpStatus = 422
  } else if (machineCode === 'not_found') {
    kind = ERROR_KIND.NOT_FOUND
    httpStatus = 404
  } else if (machineCode === 'forbidden') {
    kind = ERROR_KIND.FORBIDDEN
    httpStatus = 403
  } else if (machineCode === 'unauthorized') {
    kind = ERROR_KIND.UNAUTHORIZED
    httpStatus = 401
  }
  return {
    ok: false,
    kind,
    code: machineCode || 'internal_error',
    message: typeof res.msg === 'string' && res.msg ? res.msg : '请求失败',
    httpStatus
  }
}

function parseListResponse(res) {
  return { ok: true, ...normalizeCoupons(unwrapData(res)) }
}

function parseItemResponse(res) {
  return { ok: true, item: normalizeCouponItem(unwrapData(res)) }
}

function parseDeleteManyResponse(res) {
  const data = unwrapData(res)
  const deleted =
    data && typeof data === 'object' && Number.isInteger(Number(data.deleted))
      ? Number(data.deleted)
      : 0
  return { ok: true, deleted }
}

// fetchCouponList 查询优惠券分页列表（GET /admin/coupons）。filters 为视图层
// {page, perPage, status, scene, type, validity, wd}；client 可注入（测试用）。
export async function fetchCouponList({ page, perPage, status, scene, type, validity, wd, client } = {}) {
  const params = buildCouponsQuery({ page, perPage, status, scene, type, validity, wd })
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: '/admin/coupons',
      method: 'get',
      params,
      donNotShowLoading: true
    })
    const envErr = errorFromEnvelope(res)
    if (envErr) return envErr
    return parseListResponse(res)
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}

// createCoupon 新建优惠券（POST /admin/coupons，201）。payload 由 buildCouponPayload
// 构造；client 可注入。
export async function createCoupon({ payload, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: '/admin/coupons',
      method: 'post',
      data: payload,
      donNotShowLoading: true
    })
    const envErr = errorFromEnvelope(res)
    if (envErr) return envErr
    return parseItemResponse(res)
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}

// updateCoupon 整体替换更新优惠券（PUT /admin/coupons/:id）。client 可注入。
export async function updateCoupon({ id, payload, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: `/admin/coupons/${id}`,
      method: 'put',
      data: payload,
      donNotShowLoading: true
    })
    const envErr = errorFromEnvelope(res)
    if (envErr) return envErr
    return parseItemResponse(res)
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}

// deleteCoupon 删除单张优惠券（DELETE /admin/coupons/:id）。client 可注入。
export async function deleteCoupon({ id, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: `/admin/coupons/${id}`,
      method: 'delete',
      donNotShowLoading: true
    })
    const envErr = errorFromEnvelope(res)
    if (envErr) return envErr
    return { ok: true }
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}

// deleteManyCoupons 批量删除优惠券（DELETE /admin/coupons，body {ids}）。
// 返回 {ok:true, deleted} 或 {ok:false, ...}。client 可注入。
export async function deleteManyCoupons({ ids, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: '/admin/coupons',
      method: 'delete',
      data: { ids },
      donNotShowLoading: true
    })
    const envErr = errorFromEnvelope(res)
    if (envErr) return envErr
    return parseDeleteManyResponse(res)
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}
