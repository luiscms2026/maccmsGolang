// Local request adapter for GET /admin/schedules — uses the existing shared
// request layer (@/utils/request) and normalizes the GVA management envelope
// ({code,data,msg}) into the shape consumed by listLogic.createListModel.
// No fake data: every call goes through the real request layer to
// /admin/schedules.
//
// The endpoint is unpaginated and accepts no query parameters (v11
// Schedule::index; Go api/v1/schedules.ScheduleApi.List), so fetchScheduleList
// takes no arguments. The shared request layer resolves a GVA success
// (code===0) to `response.data` ({code,data,msg}) and rejects on non-2xx
// statuses with the axios error whose `response.data` is the GVA error body
// ({code:7,data,msg}). Both shapes are normalized here; errors (401/403/422/
// network) go through parseHttpError.

import service from '@/utils/request'
import { parseGvaListResponse, parseHttpError } from './listLogic.js'

// fetchScheduleList() → Promise<normalized result>
export async function fetchScheduleList() {
  try {
    const res = await service({
      url: '/admin/schedules',
      method: 'get',
      // The page renders its own v-loading; do not stack the global spinner.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
