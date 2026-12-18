// Local request adapter for GET /admin/comments — uses the existing shared
// request layer (@/utils/request) and normalizes the GVA management envelope
// ({code,data,msg}) into the shape consumed by listLogic.createListModel.
// No fake data: every call goes through the real request layer to /admin/comments.
//
// Kept inside the comments directory because only this page owns the
// /admin/comments list contract; menu/router wiring stays with the integrator,
// exactly like the sibling cmsadmin/* slices.

import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchCommentList(query) → Promise<normalized result>
//
// The shared request layer resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with the axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here; errors (401/403/422/network) go through parseHttpError.
export async function fetchCommentList(query) {
  try {
    const res = await service({
      url: '/admin/comments',
      method: 'get',
      params: query
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
