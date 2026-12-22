// Local request adapter for GET/DELETE /admin/user-records (v11
// app/admin/controller/UserRecord.php::index/destroy, stage 18S). Kept inside
// the user-records directory because only this page owns the
// /admin/user-records list + batch-delete contract; menu/router wiring stays
// with the integrator, exactly like the sibling cmsadmin/* slices.
//
// No fake data: every call goes through the existing shared request layer
// (@/utils/request), which resolves a GVA success (code===0) to `response.data`
// ({code,data,msg}) and rejects on non-2xx statuses with an axios error whose
// `response.data` is the GVA error body ({code:7,data,msg}). Both shapes are
// normalized here via listLogic.js; errors (401/403/422/network) go through
// parseHttpError.

import service from '@/utils/request'
import {
  parseGvaListResponse,
  parseGvaMutationResponse,
  parseHttpError
} from './listLogic.js'

// fetchUserRecordsList(query) → Promise<normalized list result>
// GET /admin/user-records with {page, per_page, mid?, type?, user_id?, from?,
// to?}. On success the result is {ok:true, items, pagination}; on failure it is
// {ok:false, code, message, httpStatus}.
export async function fetchUserRecordsList(query) {
  try {
    const res = await service({
      url: '/admin/user-records',
      method: 'get',
      params: query,
      // The page renders its own loading state; keep the global overlay quiet.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteUserRecords(ids) → Promise<normalized mutation result>
// DELETE /admin/user-records with body {ids: int[]} (1..1000 strict positive
// integers). On success the result is {ok:true, data:{deleted:n}}; on failure
// {ok:false, code, message, httpStatus}.
export async function deleteUserRecords(ids) {
  try {
    const res = await service({
      url: '/admin/user-records',
      method: 'delete',
      data: { ids },
      donNotShowLoading: true
    })
    return parseGvaMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
