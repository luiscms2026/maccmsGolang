// Local request adapters for the CMS admin actors slice — use the existing
// shared request layer (@/utils/request) and normalize the GVA management
// envelope ({code,data,msg}) into the shapes consumed by listLogic / formLogic.
// No fake data: every call goes through the real request layer to /admin/actors.

import service from '@/utils/request'
import { ACTOR_LIST_ENDPOINT, parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchActorList(query) → normalized list result ({ok, items, pagination} or
// {ok:false, code, message, httpStatus}).
export async function fetchActorList(query) {
  try {
    const res = await service({
      url: ACTOR_LIST_ENDPOINT,
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// readDetailData pulls the detail payload out of a GVA success envelope.
function readData(res) {
  if (res?.code !== 0 || !res.data) {
    throw new Error(res?.msg || '请求失败')
  }
  return res.data
}

// fetchActorDetail(id) → Promise<detail object>, throwing a normalized error on
// failure (callers route the rejection through classifyError).
export async function fetchActorDetail(id) {
  const res = await service({
    url: `${ACTOR_LIST_ENDPOINT}/${id}`,
    method: 'get',
    donNotShowLoading: true
  })
  return readData(res)
}

// saveActor routes create (POST) vs update (PUT) and returns the detail.
export async function saveActor(id, payload) {
  const res = await service({
    url: id ? `${ACTOR_LIST_ENDPOINT}/${id}` : ACTOR_LIST_ENDPOINT,
    method: id ? 'put' : 'post',
    data: payload,
    donNotShowLoading: true
  })
  return readData(res)
}

// recycleActors / restoreActors / deleteActors are the three bulk lifecycle
// calls; each returns the {updated|deleted} count payload.
async function bulk(method, url, ids) {
  const res = await service({
    url,
    method,
    data: { ids },
    donNotShowLoading: true
  })
  return readData(res)
}

export async function batchActors(ids, set) {
  return readData(await service({
    url: `${ACTOR_LIST_ENDPOINT}/batch`,
    method: 'post',
    data: { ids, set },
    donNotShowLoading: true
  }))
}

export function recycleActors(ids) {
  return bulk('post', `${ACTOR_LIST_ENDPOINT}/recycle`, ids)
}

export function restoreActors(ids) {
  return bulk('post', `${ACTOR_LIST_ENDPOINT}/restore`, ids)
}

export function deleteActors(ids) {
  return bulk('delete', ACTOR_LIST_ENDPOINT, ids)
}

// classifyError maps an axios-style rejection to { code, httpStatus, message }.
// The GVA error body is {code:7, data:{error}|null, msg}; non-2xx responses
// carry the machine code in data.error, otherwise it derives from the status.
export function classifyError(err) {
  const resp = err && err.response
  if (!resp) return { code: 'network', httpStatus: 0, message: '网络请求失败' }
  const status = resp.status
  const data = resp.data
  let code = null
  let message = resp.statusText || '请求失败'
  if (data && typeof data === 'object') {
    if (data.data && typeof data.data === 'object' && typeof data.data.error === 'string') {
      code = data.data.error
    }
    if (typeof data.msg === 'string' && data.msg) message = data.msg
    else if (typeof data.message === 'string' && data.message) message = data.message
  }
  if (!code) {
    if (status === 401) code = 'unauthorized'
    else if (status === 403) code = 'forbidden'
    else if (status === 404) code = 'not_found'
    else if (status === 422) code = 'validation_failed'
    else code = `http_${status}`
  }
  return { code, httpStatus: status, message }
}
