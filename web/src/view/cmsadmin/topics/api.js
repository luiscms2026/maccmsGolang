// 本地请求适配：把 GET /admin/topics（专题分页列表）接入既有 GVA 请求层。
//
// - 只复用 `@/utils/request`（既有请求层），不改动共享请求层；
// - 复用已有组件与 GVA 管理端信封（{code,data,msg}，code===0 成功），见
//   docs/reference/raw/gva.md「管理端 adapter 映射」；
// - `data` 形状按 v11 契约 `{items, pagination}`（openapi.tsv 行 280 对应
//   专题分页列表的 `data.items` + `data.pagination`）。
//
// 菜单接线、路由注册、权限点（topic.read）与真实鉴权交给整合人，本文件只
// 负责「查询参数 → 请求 → 归一化结果」这一段。
import service from '@/utils/request'
import { normalizePage, classifyError } from './listLogic.js'

// fetchTopicPage 查询一页专题。入参 query 为 buildQuery 产出的 params
// （{page, per_page, status?, wd?, recycle}），返回归一化结果：
//   { ok:true, items, pagination } 或 { ok:false, kind, message }。
// 不抛异常，页面据此渲染 加载/空/错误/权限 状态。
export async function fetchTopicPage(query) {
  try {
    const res = await service({
      url: '/admin/topics',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return normalizePage(res)
  } catch (err) {
    return classifyError(err)
  }
}
