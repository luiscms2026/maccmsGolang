// Local request adapter for the CMS admin arts list (GET /admin/arts).
//
// It is a thin wrapper over the shared request layer (`@/utils/request`): it
// only forwards the already-validated query produced by listLogic.buildQuery
// and returns the GVA code/data/msg envelope on success (the shared
// interceptor resolves `response.data` when `code === 0`). Auth/permission/
// error handling stays with the shared interceptor + listLogic.classifyError.
// No data is fabricated here — the page renders whatever the server returns.
import service from '@/utils/request'

export function getArtList(query = {}) {
  return service({
    url: '/admin/arts',
    method: 'get',
    params: query,
    // The page renders its own loading/empty/error states, so we opt out of
    // the global loading overlay to avoid two competing indicators.
    donNotShowLoading: true
  })
}
