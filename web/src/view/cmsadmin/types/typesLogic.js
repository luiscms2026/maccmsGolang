// CMS admin types tree: pure logic mirror of server GET /admin/types (D03
// V07945). No Vue, no axios, no DOM — everything here is plain data, so the
// page (index.vue) and the local request adapter (typesApi.js) share one tested
// source of truth and the *.test.js can exercise the interaction logic without
// a network or a store.
//
// Contract (docs/reference/domains/03-catalog.md §A1, reference/raw/routes.tsv
// line 22, v11 app/admin/controller/Type.php:43 + TypeService::tree:265):
//   GET /admin/types?mid=<1|2|3|8|9|11|12>
//   Success envelope (GVA): { code: 0, data: { items: [TypeNode, ...] }, msg }
//   Error envelope:          { code: 7, data: { error: "<machine>" }, msg }
//   HTTP statuses: 200 ok / 401 unauthorized / 403 forbidden /
//                  422 validation_failed (invalid mid)
//
// TypeNode = v11 TypeService::formatDetail + tree additions:
//   id, name, en, sort, mid, pid, status, tpl, tpl_list, tpl_detail, tpl_play,
//   tpl_down, seo_key, seo_des, seo_title, union_ids, extend, logo, pic,
//   jump_url, cc (content count; top-level = direct + rollup, child = direct
//   only), children (top-level rows only).

export const ALLOWED_MID = Object.freeze([1, 2, 3, 8, 9, 11, 12])

// v11 mac_get_mid_code(): 1=vod 2=art 3=topic 8=actor 9=role 11=website
// 12=manga. topic(3)/role(9) have no type_id column so they never contribute
// cc, but they remain valid tree filters (TypeService::ALLOWED_MID).
export const MID_LABELS = Object.freeze({
  1: '影片',
  2: '文章',
  3: '专题',
  8: '演员',
  9: '角色',
  11: '网址',
  12: '漫画'
})

export const ERROR_KIND = Object.freeze({
  UNAUTHENTICATED: 'unauthenticated',
  FORBIDDEN: 'forbidden',
  VALIDATION: 'validation',
  NOT_FOUND: 'not_found',
  SERVER: 'server',
  NETWORK: 'network'
})

// midOptions drives the filter <el-select>. "全部" is the cleared state
// (value null), so the options only carry the 7 valid module ids.
export function midOptions() {
  return ALLOWED_MID.map((m) => ({ value: m, label: `${MID_LABELS[m]} · ${m}` }))
}

// normalizeMid maps a raw filter value (number/string/null/undefined/empty) to
// the integer sent to the server, or null for "all". Returns { value, valid } —
// invalid values must not be sent; the caller surfaces a validation state
// instead of guessing.
export function normalizeMid(raw) {
  if (raw === null || raw === undefined || raw === '') {
    return { value: null, valid: true }
  }
  const n = typeof raw === 'number' ? raw : Number(raw)
  if (!Number.isInteger(n)) return { value: null, valid: false }
  if (!ALLOWED_MID.includes(n)) return { value: null, valid: false }
  return { value: n, valid: true }
}

const toStr = (v) => (v === null || v === undefined ? '' : String(v))

// normalizeNode coerces one server TypeNode to the shape the table renders.
// Missing/unknown fields fall back to safe defaults; cc is clamped to >= 0;
// children (only present on top-level rows) defaults to [].
export function normalizeNode(raw) {
  const r = raw || {}
  return {
    id: Number(r.id) || 0,
    name: toStr(r.name),
    en: toStr(r.en),
    sort: Number(r.sort) || 0,
    mid: Number(r.mid) || 0,
    pid: Number(r.pid) || 0,
    status: Number(r.status) || 0,
    tpl: toStr(r.tpl),
    tpl_list: toStr(r.tpl_list),
    tpl_detail: toStr(r.tpl_detail),
    tpl_play: toStr(r.tpl_play),
    tpl_down: toStr(r.tpl_down),
    seo_key: toStr(r.seo_key),
    seo_des: toStr(r.seo_des),
    seo_title: toStr(r.seo_title),
    union_ids: Array.isArray(r.union_ids) ? r.union_ids : [],
    extend: r.extend && typeof r.extend === 'object' ? r.extend : {},
    logo: toStr(r.logo),
    pic: toStr(r.pic),
    jump_url: toStr(r.jump_url),
    cc: Math.max(0, Number.isFinite(Number(r.cc)) ? Number(r.cc) : 0),
    children: Array.isArray(r.children) ? r.children.map(normalizeNode) : []
  }
}

// machineCodeToKind maps the v11 machine code (kept in data.error by the Go
// cmsadmin adapter) to a UI error kind. Accepts both the Go-side "unauthorized"
// and the v11 "unauthenticated" spelling.
function machineCodeToKind(code) {
  switch (code) {
    case 'unauthorized':
    case 'unauthenticated':
      return ERROR_KIND.UNAUTHENTICATED
    case 'forbidden':
      return ERROR_KIND.FORBIDDEN
    case 'validation_failed':
      return ERROR_KIND.VALIDATION
    case 'not_found':
      return ERROR_KIND.NOT_FOUND
    default:
      return ERROR_KIND.SERVER
  }
}

function fail(kind, code, message) {
  return { ok: false, error: { kind, code, message } }
}

// normalizeTreeEnvelope turns a GVA success envelope (already unwrapped by the
// shared request layer: code/data/msg) into { ok: true, items } or a failure
// into { ok: false, error: { kind, code, message } }.
export function normalizeTreeEnvelope(envelope) {
  if (envelope && typeof envelope === 'object' && envelope.code === 0) {
    const raw = envelope.data && envelope.data.items
    if (!Array.isArray(raw)) {
      return fail(ERROR_KIND.SERVER, '', '响应缺少 items 字段')
    }
    return { ok: true, items: raw.map(normalizeNode) }
  }
  const code = (envelope && envelope.data && envelope.data.error) || ''
  const msg = (envelope && envelope.msg) || ''
  return fail(machineCodeToKind(code), code, msg)
}

// classifyHttpError maps an axios-like error to a normalized failure. A missing
// response means the request never reached the server (network).
export function classifyHttpError(err) {
  if (!err || !err.response) {
    return fail(ERROR_KIND.NETWORK, '', '网络请求失败，请检查网络后重试')
  }
  const status = err.response.status
  const data = err.response.data || {}
  const code = (data.data && data.data.error) || ''
  const msg = data.msg || ''
  if (status === 401) {
    return fail(ERROR_KIND.UNAUTHENTICATED, code || 'unauthorized', msg || '未登录或身份已失效')
  }
  if (status === 403) {
    return fail(ERROR_KIND.FORBIDDEN, code || 'forbidden', msg || '没有访问分类的权限')
  }
  if (status === 422) {
    return fail(ERROR_KIND.VALIDATION, code || 'validation_failed', msg || '查询参数不合法')
  }
  if (status === 404) {
    return fail(ERROR_KIND.NOT_FOUND, code || 'not_found', msg || '资源不存在')
  }
  return fail(ERROR_KIND.SERVER, code || 'internal_error', msg || '服务器开小差了，请稍后重试')
}

// sumCc returns the total content count across the top-level rows. Each
// top-level cc already includes the rolled-up child counts (v11 tree: direct +
// rollup), so summing the top level counts each piece of content exactly once.
export function sumCc(items) {
  return (items || []).reduce((acc, n) => acc + (Number(n.cc) || 0), 0)
}

// countNodes counts every node in the (two-level) tree, recursively.
export function countNodes(items) {
  return (items || []).reduce(
    (acc, n) => acc + 1 + countNodes(n.children || []),
    0
  )
}

// statusLabel / statusType mirror the v11 status field (1 启用 / 0 禁用) for the
// status <el-tag>.
export function statusLabel(status) {
  return status === 1 ? '启用' : '禁用'
}

export function statusType(status) {
  return status === 1 ? 'success' : 'info'
}

// initialLoadState / reduceLoadState / viewState are a tiny pure state machine
// that the page drives, so the load/empty/error/permission transitions are
// asserted by tests without mounting the component.
export function initialLoadState() {
  return { loading: false, loaded: false, error: null, items: [] }
}

export function reduceLoadState(state, event) {
  switch (event.type) {
    case 'start':
      return { ...state, loading: true, error: null }
    case 'success':
      return {
        loading: false,
        loaded: true,
        error: null,
        items: event.items || []
      }
    case 'failure':
      return {
        loading: false,
        loaded: true,
        error: event.error || fail(ERROR_KIND.SERVER, '', '加载失败').error,
        items: []
      }
    default:
      return state
  }
}

// viewState derives the render branch the page shows for a given load state.
export function viewState(state) {
  if (state.error) {
    if (state.error.kind === ERROR_KIND.FORBIDDEN) return 'forbidden'
    if (state.error.kind === ERROR_KIND.UNAUTHENTICATED) return 'unauthenticated'
    return 'error'
  }
  if (!state.loaded) return 'loading'
  if (state.items.length === 0) return 'empty'
  return 'tree'
}
