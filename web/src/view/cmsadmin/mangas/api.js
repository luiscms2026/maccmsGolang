// Local request adapter for GET /admin/mangas — uses the existing shared request
// layer (@/utils/request) and normalizes the GVA management envelope
// ({code,data,msg}) into the shape consumed by listLogic.createListModel.
// No fake data: every call goes through the real request layer to /admin/mangas.

import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchMangaList(query) → Promise<normalized result>
//
// The shared request layer resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with the axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here; errors (401/403/422/network) go through parseHttpError.
export async function fetchMangaList(query) {
  try {
    const res = await service({
      url: '/admin/mangas',
      method: 'get',
      params: query,
      // The page renders its own loading/empty/error states, so we opt out of
      // the global loading overlay to avoid two competing indicators.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

export const MANGA_ENDPOINT = '/admin/mangas'

function readData(res) {
  if (res && typeof res === 'object' && typeof res.code === 'number') {
    return res.code === 0 ? res.data : null
  }
  return res && typeof res === 'object' ? res.data : null
}

export async function fetchMangaDetail(id) {
  const res = await service({ url: `${MANGA_ENDPOINT}/${id}`, method: 'get', donNotShowLoading: true })
  return readData(res)
}

export async function saveManga(id, payload) {
  const res = await service({
    url: id ? `${MANGA_ENDPOINT}/${id}` : MANGA_ENDPOINT,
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

export function recycleMangas(ids) {
  return bulk('post', `${MANGA_ENDPOINT}/recycle`, ids)
}

export function restoreMangas(ids) {
  return bulk('post', `${MANGA_ENDPOINT}/restore`, ids)
}

export function deleteMangas(ids) {
  return bulk('delete', MANGA_ENDPOINT, ids)
}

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
