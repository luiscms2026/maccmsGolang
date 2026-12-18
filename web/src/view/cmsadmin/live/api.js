// Local request adapter for the live-channel admin endpoints (server/api/v1/
// live, v11 app/admin/controller/Live.php). It uses the existing shared request
// layer (@/utils/request) and normalizes the GVA management envelope
// ({code,data,msg}) into the shape consumed by listLogic.js. No fake data:
// every call goes through the real request layer to /admin/lives*.

import service from '@/utils/request'
import { parseGvaResponse, parseHttpError, parseListData } from './listLogic.js'

// fetchLiveList(query) → Promise<normalized result>
//   { ok:true, items, pagination } | { ok:false, code, message, httpStatus }
export async function fetchLiveList(query) {
  try {
    const res = await service({
      url: '/admin/lives',
      method: 'get',
      params: query
    })
    const parsed = parseGvaResponse(res, 200)
    if (!parsed.ok) return parsed
    return parseListData(parsed.data)
  } catch (err) {
    return parseHttpError(err)
  }
}

// fetchLiveDetail(id) → Promise<{ ok:true, data:<channel> } | error>
export async function fetchLiveDetail(id) {
  try {
    const res = await service({
      url: `/admin/lives/${id}`,
      method: 'get'
    })
    return parseGvaResponse(res, 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// createLive(payload) → Promise<{ ok:true, data:<channel> } | error>
export async function createLive(payload) {
  try {
    const res = await service({
      url: '/admin/lives',
      method: 'post',
      data: payload
    })
    return parseGvaResponse(res, 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateLive(id, payload) → Promise<{ ok:true, data:<channel> } | error>
export async function updateLive(id, payload) {
  try {
    const res = await service({
      url: `/admin/lives/${id}`,
      method: 'put',
      data: payload
    })
    return parseGvaResponse(res, 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteLives(ids) → Promise<{ ok:true, data:{deleted} } | error>
export async function deleteLives(ids) {
  try {
    const res = await service({
      url: '/admin/lives',
      method: 'delete',
      data: { ids }
    })
    return parseGvaResponse(res, 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// batchLives(ids, set) → Promise<{ ok:true, data:{matched,updated,...} } | error>
export async function batchLives(ids, set) {
  try {
    const res = await service({
      url: '/admin/lives/batch',
      method: 'post',
      data: { ids, set }
    })
    return parseGvaResponse(res, 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
