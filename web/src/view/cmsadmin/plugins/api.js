// Local request adapter for the D07 plugin list slice (GET /admin/plugins).
//
// It wraps the existing request layer (@/utils/request) and issues the
// contract-compliant query. It does not register routes, menus, or shared
// wiring — mounting stays with the integrator, exactly like the sibling
// cmsadmin/* slices.
import service from '@/utils/request'

// getPluginList issues GET /admin/plugins with the v11 query params
// (search/offset/limit/legacy_meta). The caller owns the view state: on
// success the GVA request layer resolves to { code, data, msg }; on HTTP 401/
// 403/422 the layer rejects with an axios-style error carrying
// error.response.status and error.response.data.
export const getPluginList = (params) => {
  return service({
    url: '/admin/plugins',
    method: 'get',
    params,
    // The page renders its own v-loading; do not stack the global spinner.
    donNotShowLoading: true
  })
}
