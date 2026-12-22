// 本地请求适配：把专题分页列表 / CRUD 接入既有 GVA 请求层。只复用
// `@/utils/request`，不改动共享请求层；GVA 管理端信封 {code,data,msg}。
import service from '@/utils/request'
import { normalizePage, classifyError } from './listLogic.js'

export const TOPIC_ENDPOINT = '/admin/topics'

export async function fetchTopicPage(query) {
  try {
    const res = await service({
      url: TOPIC_ENDPOINT,
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return normalizePage(res)
  } catch (err) {
    return classifyError(err)
  }
}

function readData(res) {
  if (res && typeof res === 'object' && typeof res.code === 'number') {
    return res.code === 0 ? res.data : null
  }
  return res && typeof res === 'object' ? res.data : null
}

export async function fetchTopicDetail(id) {
  const res = await service({ url: `${TOPIC_ENDPOINT}/${id}`, method: 'get', donNotShowLoading: true })
  return readData(res)
}

export async function saveTopic(id, payload) {
  const res = await service({
    url: id ? `${TOPIC_ENDPOINT}/${id}` : TOPIC_ENDPOINT,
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

export function recycleTopics(ids) {
  return bulk('post', `${TOPIC_ENDPOINT}/recycle`, ids)
}

export function restoreTopics(ids) {
  return bulk('post', `${TOPIC_ENDPOINT}/restore`, ids)
}

export function deleteTopics(ids) {
  return bulk('delete', TOPIC_ENDPOINT, ids)
}

// classifyCrudError 映射 axios 拒绝为 { code, httpStatus, message }。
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
