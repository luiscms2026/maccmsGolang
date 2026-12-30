// Local request adapters for the CMS admin roles CRUD — use the existing shared
// request layer (@/utils/request) and the GVA code/data/msg envelope. No fake
// data: every call goes through the real request layer to /admin/roles.

import service from '@/utils/request'
import { ROLE_LIST_ENDPOINT, parseGvaListResponse, parseHttpError } from './listLogic.js'

export async function fetchRoleList(query) {
  try {
    const res = await service({
      url: ROLE_LIST_ENDPOINT,
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

function readData(res) {
  if (res && typeof res === 'object' && typeof res.code === 'number') {
    return res.code === 0 ? res.data : null
  }
  return res && typeof res === 'object' ? res.data : null
}

export async function fetchRoleDetail(id) {
  const res = await service({
    url: `${ROLE_LIST_ENDPOINT}/${id}`,
    method: 'get',
    donNotShowLoading: true
  })
  return readData(res)
}

export async function saveRole(id, payload) {
  const res = await service({
    url: id ? `${ROLE_LIST_ENDPOINT}/${id}` : ROLE_LIST_ENDPOINT,
    method: id ? 'put' : 'post',
    data: payload,
    donNotShowLoading: true
  })
  return readData(res)
}

async function bulk(method, url, ids) {
  const res = await service({ url, method, data: { ids }, donNotShowLoading: true })
  return readData(res)
}

export function recycleRoles(ids) {
  return bulk('post', `${ROLE_LIST_ENDPOINT}/recycle`, ids)
}

export function restoreRoles(ids) {
  return bulk('post', `${ROLE_LIST_ENDPOINT}/restore`, ids)
}

export function deleteRoles(ids) {
  return bulk('delete', ROLE_LIST_ENDPOINT, ids)
}

// classifyCrudError maps an axios-style rejection to { code, httpStatus, message }.
export function classifyCrudError(err) {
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
