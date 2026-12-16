import service from '@/utils/request'

// Local request adapter for GET /admin/permissions (01-admin.md A7, V06256).
// It reuses the shared axios instance (@/utils/request) without modifying the
// shared request layer; the route mount and menu wiring stay with the
// integrator.
//
// Resolves to the GVA envelope {code, data: {total, groups}, msg} on success.
// HTTP 401/403/4xx reject (the shared interceptor handles the 401 redirect and
// emits the global error notice); callers classify the rejection with
// catalog.classifyError to render the forbidden/error state.
export function fetchPermissionCatalog() {
  return service({
    url: '/admin/permissions',
    method: 'get',
    // The page owns its loading state; don't trigger the global spinner.
    donNotShowLoading: true
  })
}
