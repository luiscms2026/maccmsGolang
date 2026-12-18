// Local request adapter for the admin member detail/edit/action endpoints
// (v11 app/admin/controller/User.php, Go server/service/member/admin N087
// HTTP wiring). It uses the existing shared request layer (@/utils/request)
// and normalizes the GVA management envelope ({code,data,msg}) into the shape
// consumed by userManageLogic.js. No fake data: every call goes through the
// real request layer to /admin/users*.
//
// The shared request layer resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with the axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here; errors (401/403/404/422/network) go through parseHttpError.
//
// 请求层用惰性 import：node --test 只解析本模块与 userManageLogic.js（无 @/
// 别名），生产路径首次真实调用时才解析 @/utils/request。每个函数接受可注入的
// `client`（测试用合成 client），缺省为既有请求层 service。

import {
  detailPath,
  updateProfilePath,
  statusPath,
  BATCH_STATUS_PATH,
  groupsPath,
  passwordPath,
  DELETE_PATH,
  parseGvaResponse,
  parseHttpError,
  parseDetailData
} from './userManageLogic.js'

let defaultClient

async function resolveClient(client) {
  if (client) return client
  if (!defaultClient) {
    const mod = await import('@/utils/request')
    defaultClient = mod.default
  }
  return defaultClient
}

// fetchUserDetail(id, client?) → Promise<{ ok:true, data:<detail> } | error>
// (V25519)
export async function fetchUserDetail(id, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: detailPath(id),
      method: 'get',
      donNotShowLoading: true
    })
    const parsed = parseGvaResponse(res, res && res.status ? res.status : 200)
    if (!parsed.ok) return parsed
    return parseDetailData(parsed.data)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateUserProfile(id, payload, client?) → Promise<{ ok:true, data:<detail> } |
// error> (V25551 编辑基础资料 — 后端 updateProfile 切片待整合人补齐后接线)
export async function updateUserProfile(id, payload, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: updateProfilePath(id),
      method: 'put',
      data: payload,
      donNotShowLoading: true
    })
    const parsed = parseGvaResponse(res, res && res.status ? res.status : 200)
    if (!parsed.ok) return parsed
    return parseDetailData(parsed.data)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateUserStatus(id, status, client?) → Promise<{ ok:true, data:<detail> } |
// error> (V25600 改状态)
export async function updateUserStatus(id, status, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: statusPath(id),
      method: 'put',
      data: { status },
      donNotShowLoading: true
    })
    const parsed = parseGvaResponse(res, res && res.status ? res.status : 200)
    if (!parsed.ok) return parsed
    return parseDetailData(parsed.data)
  } catch (err) {
    return parseHttpError(err)
  }
}

// batchUpdateUserStatus(ids, status, client?) → Promise<{ ok:true, data:{updated} } |
// error> (V25656 批量改状态)
export async function batchUpdateUserStatus(ids, status, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: BATCH_STATUS_PATH,
      method: 'put',
      data: { ids, status },
      donNotShowLoading: true
    })
    return parseGvaResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateUserGroups(id, payload, client?) → Promise<{ ok:true, data:<detail> } |
// error> (V25759 分配会员组与 VIP 到期)
export async function updateUserGroups(id, payload, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: groupsPath(id),
      method: 'put',
      data: payload,
      donNotShowLoading: true
    })
    const parsed = parseGvaResponse(res, res && res.status ? res.status : 200)
    if (!parsed.ok) return parsed
    return parseDetailData(parsed.data)
  } catch (err) {
    return parseHttpError(err)
  }
}

// resetUserPassword(id, newPassword, client?) → Promise<{ ok:true, data:<empty> } |
// error> (V25838 重置密码)
export async function resetUserPassword(id, newPassword, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: passwordPath(id),
      method: 'put',
      data: { new_password: newPassword },
      donNotShowLoading: true
    })
    return parseGvaResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteUsers(ids, client?) → Promise<{ ok:true, data:{deleted} } | error>
// (V25347 批量删除)
export async function deleteUsers(ids, client) {
  const http = await resolveClient(client)
  try {
    const res = await http({
      url: DELETE_PATH,
      method: 'delete',
      data: { ids },
      donNotShowLoading: true
    })
    return parseGvaResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
