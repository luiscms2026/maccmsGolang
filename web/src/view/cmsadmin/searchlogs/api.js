// Local request adapters for the D04 admin search-log slice
// (server/api/v1/search/admin/searchlog.go). Kept inside the searchlogs directory
// because only this page owns the /admin/search-logs list contract and the
// /admin/search-logs/refresh-hot refresh contract; menu/router wiring stays with
// the integrator, exactly like the sibling cmsadmin/* slices.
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
  parseRefreshResponse,
  parseHttpError
} from './listLogic.js'

// fetchSearchLogList(query) → Promise<normalized list result>
// GET /admin/search-logs with {page, per_page, keyword?, mid?}. The caller owns
// the view state: on success the result is {ok:true, items, pagination}; on
// failure it is {ok:false, code, message, httpStatus}.
export async function fetchSearchLogList(query) {
  try {
    const res = await service({
      url: '/admin/search-logs',
      method: 'get',
      params: query
    })
    return parseGvaListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// refreshHotWords() → Promise<normalized refresh result>
// POST /admin/search-logs/refresh-hot (no body). On success the result is
// {ok:true, locked, batches, rows, aborted}; on failure it is the normalized
// {ok:false, code, message, httpStatus}. The caller decides whether to reload
// the list afterwards (a successful refresh drains the buffer into the table).
export async function refreshHotWords() {
  try {
    const res = await service({
      url: '/admin/search-logs/refresh-hot',
      method: 'post'
    })
    return parseRefreshResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
