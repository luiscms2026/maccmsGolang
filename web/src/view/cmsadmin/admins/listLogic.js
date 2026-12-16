// CMS admin accounts list logic (pure, no requests, no Vue, no DOM).
//
// This module is the frontend mirror of server/api/v1/cmsadmin/admins.go List
// (GET /admin/admins — 01-admin.md A6, trace V05775): page/per_page pagination,
// name/status filtering, the whitelisted DTO {id,name,status,authority_id} and
// the GVA envelope {code,data:{list,total},msg}. Everything is a plain
// function, so the data flow (search → query build → fetch → map → state
// classification) can be driven and tested without a network or a real store.
// No admin data is fabricated anywhere in this module.

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20

// v11 admin.status semantics (01-admin C): 0 禁用 / 1 正常.
export const STATUS_DISABLED = 0
export const STATUS_ENABLED = 1

const isPositiveInt = (v) =>
  typeof v === 'number' && Number.isFinite(v) && Number.isInteger(v) && v > 0

const normalizePositiveInt = (v, fallback) => (isPositiveInt(v) ? v : fallback)

// toStatusNumber accepts 0/1 as number or '0'/'1' as string, else null.
export function toStatusNumber(v) {
  if (v === STATUS_DISABLED || v === STATUS_ENABLED) return v
  if (v === '0') return STATUS_DISABLED
  if (v === '1') return STATUS_ENABLED
  return null
}

// buildListQuery builds the GET query for /admin/admins. Mirrors v11
// ALLOWED_LIST_FILTER_KEYS = ['name','status'] plus the pagination keys the
// controller handles separately. An empty/whitespace name and an unset status
// are omitted, so the request never sends meaningless filters.
export function buildListQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, name = '', status = null } = {}) {
  const query = {
    page: normalizePositiveInt(page, DEFAULT_PAGE),
    per_page: normalizePositiveInt(perPage, DEFAULT_PER_PAGE)
  }
  const trimmed = typeof name === 'string' ? name.trim() : ''
  if (trimmed !== '') query.name = trimmed
  const s = toStatusNumber(status)
  if (s !== null) query.status = s
  return query
}

// statusLabel maps v11 admin.status to display text.
export function statusLabel(status) {
  const s = toStatusNumber(status)
  if (s === STATUS_ENABLED) return '正常'
  if (s === STATUS_DISABLED) return '禁用'
  return '未知'
}

// isSuccessEnvelope recognizes the GVA success envelope (code === 0).
export function isSuccessEnvelope(body) {
  return !!body && typeof body === 'object' && body.code === 0
}

// normalizeRow maps a raw DTO row to the view row. Fields absent from the
// whitelist are never invented; unknown statuses surface as '未知'.
export function normalizeRow(row) {
  const src = row && typeof row === 'object' ? row : {}
  return {
    id: src.id ?? null,
    name: typeof src.name === 'string' ? src.name : '',
    status: src.status,
    statusLabel: statusLabel(src.status),
    authorityId: src.authority_id ?? null
  }
}

// mapListBody maps the GVA envelope to {ok:true, rows, total} on success, or
// {ok:false, error} when the body is not a success envelope (e.g. code 7).
export function mapListBody(body) {
  if (!isSuccessEnvelope(body)) {
    return {
      ok: false,
      error: (body && body.data && body.data.error) || 'internal_error'
    }
  }
  const data = body.data && typeof body.data === 'object' ? body.data : {}
  const raw = Array.isArray(data.list) ? data.list : []
  const total = Number.isFinite(data.total) ? data.total : raw.length
  return { ok: true, rows: raw.map(normalizeRow), total }
}

// errorKind maps an axios-style rejection to a state discriminator. 401 is
// handled by the shared request layer (redirect to login); 403 means the
// actor lacks admin.read and must render the permission state.
export function errorKind(err) {
  const status = err && err.response ? err.response.status : null
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  return 'error'
}

// classifyState derives a single view state from the reactive inputs, in
// precedence order: loading > forbidden > error > empty > ready.
export function classifyState({ loading = false, forbidden = false, error = false, rows = [] } = {}) {
  if (loading) return 'loading'
  if (forbidden) return 'forbidden'
  if (error) return 'error'
  if (!Array.isArray(rows) || rows.length === 0) return 'empty'
  return 'ready'
}

// loadListPage drives the search/pagination data flow: build the query from
// criteria, fetch through the injected client, and map the envelope. It throws
// on transport/HTTP errors (the caller classifies the rejection via errorKind).
export async function loadListPage(fetchList, criteria) {
  const query = buildListQuery(criteria)
  const body = await fetchList(query)
  return mapListBody(body)
}
