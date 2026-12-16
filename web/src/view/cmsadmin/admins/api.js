import service from '@/utils/request'

// Local request adapter for GET /admin/admins (server/api/v1/cmsadmin/admins.go
// List). Kept inside the admins directory because only this page owns the
// /admin/admins list contract; menu/router wiring stays with the integrator.
//
// The shared request layer returns the GVA envelope {code,data,msg} on
// success, and rejects on HTTP error statuses (401/403/422/500). This adapter
// only forwards the query; response mapping lives in ./listLogic.js.
export function fetchAdminList(params) {
  return service({
    url: '/admin/admins',
    method: 'get',
    params
  })
}
