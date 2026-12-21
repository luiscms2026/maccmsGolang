// Local request adapters for the CMS admin arts CRUD — use the existing shared
// request layer (@/utils/request) and the GVA code/data/msg envelope. No fake
// data: every call goes through the real request layer to /admin/arts.

import service from '@/utils/request'

export const ART_ENDPOINT = '/admin/arts'

// readData pulls the `data` payload out of a GVA success envelope.
function readData(res) {
  if (res && typeof res === 'object' && typeof res.code === 'number') {
    return res.code === 0 ? res.data : null
  }
  return res && typeof res === 'object' ? res.data : null
}

export async function fetchArtDetail(id) {
  const res = await service({
    url: `${ART_ENDPOINT}/${id}`,
    method: 'get',
    donNotShowLoading: true
  })
  return readData(res)
}

export async function saveArt(id, payload) {
  const res = await service({
    url: id ? `${ART_ENDPOINT}/${id}` : ART_ENDPOINT,
    method: id ? 'put' : 'post',
    data: payload,
    donNotShowLoading: true
  })
  return readData(res)
}

async function bulk(method, url, ids) {
  const res = await service({
    url,
    method,
    data: { ids },
    donNotShowLoading: true
  })
  return readData(res)
}

export function recycleArts(ids) {
  return bulk('post', `${ART_ENDPOINT}/recycle`, ids)
}

export function restoreArts(ids) {
  return bulk('post', `${ART_ENDPOINT}/restore`, ids)
}

export function deleteArts(ids) {
  return bulk('delete', ART_ENDPOINT, ids)
}

// classifyError maps an axios-style rejection to { code, httpStatus, message }.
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
