// Local request adapter for GET /admin/notifications — uses the existing shared
// request layer (@/utils/request) and normalizes the GVA management envelope
// ({code,data,msg}) into the shape consumed by listLogic.createListModel.
// No fake data: every call goes through the real request layer to
// /admin/notifications. Menu/router wiring stays with the integrator.

import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchNotificationList(query) → Promise<normalized result>
//
// The shared request layer resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with the axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here; errors (401/403/422/network) go through parseHttpError.
export async function fetchNotificationList(query) {
  try {
    const res = await service({
      url: '/admin/notifications',
      method: 'get',
      params: query,
      // The page renders its own v-loading; do not stack the global spinner.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
