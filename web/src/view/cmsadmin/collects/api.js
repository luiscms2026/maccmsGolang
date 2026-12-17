// 本地请求适配：GET /admin/collects（资源站分页列表）接入既有 GVA 请求层。
//
// - 只复用 `@/utils/request`（既有请求层，不改动）；
// - 管理端信封 {code,data,msg}（code===0 成功），`data={items,pagination}`，
//   见 server/api/v1/collect/collects/collects.go 的 response.OkWithData；
// - 错误（401/403/422/404/网络）经 parseHttpError 归一化。
//
// 菜单接线、路由注册、权限点（collect.read）与真实鉴权交给整合人，本文件只
// 负责「查询参数 → 请求 → 归一化结果」这一段。无任何伪造数据：每个调用都走
// 真实请求层打到 /admin/collects。
import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchCollectList(query) → Promise<归一化结果>
//
// 共享请求层把成功 GVA 响应 resolve 为 `response.data`（{code,data,msg}），并在
// 非 2xx 时以 axios 拒绝，其 `error.response.data` 为 GVA 错误体（{code:7,data,
// msg}）。两种形态都在此归一化；错误（401/403/422/网络）走 parseHttpError。
export async function fetchCollectList(query) {
  try {
    const res = await service({
      url: '/admin/collects',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
