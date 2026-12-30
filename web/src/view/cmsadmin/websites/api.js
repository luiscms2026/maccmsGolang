// 本地请求适配：把 GET /admin/websites（网址分页列表）接入既有 GVA 请求层。
//
// - 只复用 `@/utils/request`（既有请求层），不改动共享请求层；
// - 复用既有组件与 GVA 管理端信封（{code,data,msg}，code===0 成功），见
//   docs/reference/raw/gva.md「在管理端 adapter 映射，不混成一个信封」；
// - `data` 形状按契约 `{items, pagination}`（server/api/v1/cmsadmin/websites/
//   websites.go List 的 websiteListItemView + pagination）。
//
// 菜单接线、路由注册、权限点（website.read）与真实鉴权交给整合人，本文件只
// 负责「查询参数 → 请求 → 归一化结果」这一段，不发 `repeat`（Go 侧未实现
// repeat=1 投影，会 500）。
import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchWebsiteList(query) → Promise<归一化结果>
//
// 共享请求层在 2xx 成功（code===0）时 resolve 到 response.data
// （{code,data,msg}），在非 2xx 状态上以 axios 错误 reject（error.response.
// data 为 GVA 失败信封 {code:7,data,msg}）。两种形状都在此归一化；401/403/
// 422/网络错误走 parseHttpError。
export async function fetchWebsiteList(query) {
  try {
    const res = await service({
      url: '/admin/websites',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

export const WEBSITE_ENDPOINT = '/admin/websites'

function readData(res) {
  if (res && typeof res === 'object' && typeof res.code === 'number') {
    return res.code === 0 ? res.data : null
  }
  return res && typeof res === 'object' ? res.data : null
}

export async function fetchWebsiteDetail(id) {
  const res = await service({ url: `${WEBSITE_ENDPOINT}/${id}`, method: 'get', donNotShowLoading: true })
  return readData(res)
}

export async function saveWebsite(id, payload) {
  const res = await service({
    url: id ? `${WEBSITE_ENDPOINT}/${id}` : WEBSITE_ENDPOINT,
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

export function recycleWebsites(ids) {
  return bulk('post', `${WEBSITE_ENDPOINT}/recycle`, ids)
}

export function restoreWebsites(ids) {
  return bulk('post', `${WEBSITE_ENDPOINT}/restore`, ids)
}

export function deleteWebsites(ids) {
  return bulk('delete', WEBSITE_ENDPOINT, ids)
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
