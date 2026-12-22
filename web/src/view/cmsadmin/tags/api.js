// Local request adapter for GET/POST/PUT/DELETE /admin/tags (v11
// app/admin/controller/Tag.php::index/store/update/destroy). Kept inside the
// tags directory because only this page owns the /admin/tags contract;
// menu/router wiring stays with the integrator, exactly like the sibling
// cmsadmin/* slices.
//
// No fake data: every call goes through the existing shared request layer
// (@/utils/request), which resolves a GVA success (code===0) to `response.data`
// and rejects on non-2xx statuses with an axios error whose `response.data` is
// the GVA error body. Both shapes are normalized here via listLogic.js /
// formLogic.js.

import service from '@/utils/request'
import { parseListResponse, classifyError } from './listLogic.js'
import { parseMutationResponse, classifyMutationError } from './formLogic.js'

// fetchTagsList(query) → Promise<normalized list result>
export async function fetchTagsList(query) {
  try {
    const res = await service({
      url: '/admin/tags',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseListResponse(res)
  } catch (err) {
    return { ok: false, items: [], pagination: null, error: classifyError(err) }
  }
}

// createTag(name) → Promise<normalized mutation result>
export async function createTag(name) {
  try {
    const res = await service({
      url: '/admin/tags',
      method: 'post',
      data: { name },
      donNotShowLoading: true
    })
    return parseMutationResponse(res)
  } catch (err) {
    const e = classifyMutationError(err)
    return { ok: false, data: null, error: { code: e.code, message: e.message } }
  }
}

// updateTag(id, name) → Promise<normalized mutation result>
export async function updateTag(id, name) {
  try {
    const res = await service({
      url: `/admin/tags/${id}`,
      method: 'put',
      data: { name },
      donNotShowLoading: true
    })
    return parseMutationResponse(res)
  } catch (err) {
    const e = classifyMutationError(err)
    return { ok: false, data: null, error: { code: e.code, message: e.message } }
  }
}

// deleteTags(ids) → Promise<normalized mutation result>
export async function deleteTags(ids) {
  try {
    const res = await service({
      url: '/admin/tags',
      method: 'delete',
      data: { ids },
      donNotShowLoading: true
    })
    return parseMutationResponse(res)
  } catch (err) {
    const e = classifyMutationError(err)
    return { ok: false, data: null, error: { code: e.code, message: e.message } }
  }
}
