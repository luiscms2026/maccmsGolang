// Local request adapter for the /admin/live-categories* route family — uses the
// existing shared request layer (@/utils/request) and normalizes the GVA
// management envelope ({code,data,msg}) into the shapes consumed by listLogic.
// No fake data: every call goes through the real request layer (or the injected
// test client).
//
//   GET    /admin/live-categories      → fetchCategoryList (query: {page, per_page})
//   POST   /admin/live-categories      → createCategory (payload)
//   GET    /admin/live-categories/:id  → fetchCategoryDetail
//   PUT    /admin/live-categories/:id  → updateCategory
//   DELETE /admin/live-categories/:id  → deleteCategory (returns moved count)

import {
  parseGvaListResponse,
  parseGvaCategoryResponse,
  parseGvaDeleteResponse,
  parseHttpError
} from './listLogic.js'

let defaultClient

// The shared request layer is imported lazily so node --test only parses this
// module and listLogic.js (no @/ alias resolution); the production path resolves
// @/utils/request on the first real call. resolveClient is awaited inside each
// caller's try block so a dynamic-import failure (e.g. the alias not resolving
// in a bare node run) surfaces as a normalized network error instead of an
// unhandled rejection in onSubmit/onDelete.
async function resolveClient(client) {
  if (client) return client
  if (!defaultClient) {
    const mod = await import('@/utils/request')
    defaultClient = mod.default
  }
  return defaultClient
}

// fetchCategoryList(query, client) → normalized list result. `query` is the
// wire query produced by listLogic.buildListQuery (keys page/per_page); it is
// forwarded unchanged so a changed page size is actually sent — the list model
// passes {page, per_page}, and this adapter must not rename or drop the
// per_page key (that rename is the source of the "page size never changes" bug).
// Returns {ok:true, items, pagination} | {ok:false, code, message, httpStatus}.
export async function fetchCategoryList(query = {}, client) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: '/admin/live-categories',
      method: 'get',
      params: query,
      // The page renders its own loading state; keep the global overlay quiet.
      donNotShowLoading: true
    })
    return parseGvaListResponse(res)
  } catch (err) {
    return parseHttpError(err)
  }
}

// fetchCategoryDetail({id, client}) → normalized category result.
export async function fetchCategoryDetail({ id, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: `/admin/live-categories/${id}`,
      method: 'get',
      donNotShowLoading: true
    })
    return parseGvaCategoryResponse(res)
  } catch (err) {
    return parseHttpError(err)
  }
}

// createCategory({payload, client}) → normalized category result.
export async function createCategory({ payload, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: '/admin/live-categories',
      method: 'post',
      data: payload,
      donNotShowLoading: true
    })
    return parseGvaCategoryResponse(res)
  } catch (err) {
    return parseHttpError(err)
  }
}

// updateCategory({id, payload, client}) → normalized category result.
export async function updateCategory({ id, payload, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: `/admin/live-categories/${id}`,
      method: 'put',
      data: payload,
      donNotShowLoading: true
    })
    return parseGvaCategoryResponse(res)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteCategory({id, client}) → normalized delete result carrying the moved
// channel count ({ok:true, moved}).
export async function deleteCategory({ id, client } = {}) {
  try {
    const http = await resolveClient(client)
    const res = await http({
      url: `/admin/live-categories/${id}`,
      method: 'delete',
      donNotShowLoading: true
    })
    return parseGvaDeleteResponse(res)
  } catch (err) {
    return parseHttpError(err)
  }
}
