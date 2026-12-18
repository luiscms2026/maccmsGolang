// D17 开放应用凭据分页列表（GET /admin/open-apps）本地请求适配器。
//
// 只在这里发请求（复用既有请求层 @/utils/request 的 axios 实例 service），
// 页面 index.vue 不直接接触请求细节。返回归一化结果，便于测试与状态机驱动。
//
//   - 成功：{ ok: true, items, page, perPage, total, totalPages }
//   - 失败：{ ok: false, kind, code, message }
//
// 无伪造数据：listOpenApps 永远通过注入的 client（默认既有请求层）取数；测试
// 注入合成 client，生产接线由整合人把 /admin/open-apps 路由挂到真实后端。
//
// 请求层用惰性 import：node --test 只解析本模块与 openAppsLogic.js（无 @/ 别名），
// 生产路径首次真实调用时才解析 @/utils/request。
import {
  buildOpenAppsQuery,
  unwrapData,
  normalizeOpenApps,
  classifyError
} from './openAppsLogic.js'

let defaultClient

async function resolveClient(client) {
  if (client) return client
  if (!defaultClient) {
    const mod = await import('@/utils/request')
    defaultClient = mod.default
  }
  return defaultClient
}

// listOpenApps 查询开放应用凭据分页列表。
//   options.page    页码（1 起，缺省 1）
//   options.perPage 每页条数（1..100，缺省 20）
//   options.status  状态过滤（0 禁用 / 1 启用；缺省不过滤）
//   options.client  可注入的请求函数（测试用），缺省为既有请求层 service
export async function listOpenApps({ page, perPage, status, client } = {}) {
  const params = buildOpenAppsQuery(page, perPage, status)
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: '/admin/open-apps',
      method: 'get',
      params
    })
    return { ok: true, ...normalizeOpenApps(unwrapData(res)) }
  } catch (err) {
    return { ok: false, ...classifyError(err) }
  }
}
