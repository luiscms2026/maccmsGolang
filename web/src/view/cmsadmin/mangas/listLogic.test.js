import test from 'node:test'
import assert from 'node:assert/strict'
import axios from 'axios'

import {
  ORDER_OPTIONS,
  DEFAULT_ORDER,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PIC_OPTIONS,
  CHECK_STATE,
  SEO_AI_STATUS,
  PERMISSION_DENIED_MSG,
  mangaFilterFields,
  validateFilterValue,
  normalizeFilters,
  validateQuery,
  buildQuery,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  statusLabel,
  picLabel,
  checkStateLabel,
  seoAiStatusLabel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const oneItem = [
  {
    id: 1,
    type_id: 3,
    type_id_1: 0,
    name: '测试漫画',
    sub: '第一话',
    status: 1,
    level: 0,
    is_locked: 0,
    pic: '',
    author: '作者',
    serial: '连载中',
    total: 12,
    chapter_count: 8,
    source_count: 2,
    hits: 100,
    score: 8.5,
    seo_ai_status: 0,
    check_state: 1,
    check_reason: '',
    check_time: 0
  }
]

// ---- Query-shape constants ---------------------------------------------------

test('contract constants mirror MangaListValidate/MangaListFilter', () => {
  assert.deepEqual(ORDER_OPTIONS, ['updated_at', 'id', 'hits', 'hits_day', 'hits_week', 'hits_month'])
  assert.equal(DEFAULT_ORDER, 'updated_at')
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.deepEqual(PIC_OPTIONS, ['empty', 'external', 'sync_failed'])
  assert.equal(mangaFilterFields.length, 10)
  assert.deepEqual(
    mangaFilterFields.map((f) => f.key),
    ['type_id', 'level', 'status', 'is_locked', 'has_points', 'has_chapters', 'pic', 'wd', 'recycle', 'check']
  )
})

test('validateQuery accepts the defaults', () => {
  const res = validateQuery({})
  assert.equal(res.ok, true)
  assert.deepEqual(res.errors, [])
})

test('validateFilterValue returns normalized values or rejects invalid ones', () => {
  const uintField = mangaFilterFields.find((f) => f.key === 'type_id')
  assert.deepEqual(validateFilterValue(uintField, '3'), { ok: true, value: 3 })
  assert.equal(validateFilterValue(uintField, '').ok, true)
  assert.equal(validateFilterValue(uintField, '').value, null)
  assert.equal(validateFilterValue(uintField, '0').ok, false) // min 1
  assert.equal(validateFilterValue(uintField, '01').ok, false) // leading zero

  const flagField = mangaFilterFields.find((f) => f.key === 'has_chapters')
  assert.deepEqual(validateFilterValue(flagField, '1'), { ok: true, value: 1 })
  assert.deepEqual(validateFilterValue(flagField, '0'), { ok: true, value: 0 })
  assert.equal(validateFilterValue(flagField, '2').ok, false)

  // boolFlag 只接受 1/'1'/0/'0'，wire 形式统一为字符串 '1'/'0'。
  const boolField = mangaFilterFields.find((f) => f.key === 'recycle')
  assert.deepEqual(validateFilterValue(boolField, true), { ok: true, value: '1' })
  assert.deepEqual(validateFilterValue(boolField, false), { ok: true, value: '0' })
  assert.deepEqual(validateFilterValue(boolField, '1'), { ok: true, value: '1' })
  assert.deepEqual(validateFilterValue(boolField, '0'), { ok: true, value: '0' })
  assert.equal(validateFilterValue(boolField, 'x').ok, false)
})

test('normalizeFilters drops empty values, rejects unknown keys', () => {
  const { filters, errors } = normalizeFilters({ wd: ' 测试 ', status: '', bogus: 1 })
  assert.deepEqual(errors.map((e) => e.field), ['bogus'])
  assert.deepEqual(filters, { wd: '测试' })
})

test('normalizeFilters emits recycle in wire form (1/0), never boolean', () => {
  assert.deepEqual(normalizeFilters({ recycle: false }).filters, { recycle: '0' })
  assert.deepEqual(normalizeFilters({ recycle: true }).filters, { recycle: '1' })
})

test('validateQuery rejects out-of-range page/per_page', () => {
  assert.equal(validateQuery({ page: '0' }).ok, false)
  assert.equal(validateQuery({ page: '-1' }).ok, false)
  assert.equal(validateQuery({ per_page: '0' }).ok, false)
  assert.equal(validateQuery({ per_page: '101' }).ok, false)
  assert.equal(validateQuery({ page: '1', per_page: '100' }).ok, true)
})

test('validateQuery rejects invalid order and repeat', () => {
  assert.equal(validateQuery({ order: 'bogus' }).ok, false)
  assert.equal(validateQuery({ order: 'level' }).ok, false) // manga order 不含 level
  assert.equal(validateQuery({ repeat: '2' }).ok, false)
  assert.equal(validateQuery({ repeat: '1' }).ok, true)
  assert.equal(validateQuery({ repeat: '0' }).ok, true)
})

test('validateQuery rejects unknown filter keys (422 validation_failed)', () => {
  const res = validateQuery({ evil_key: '1' })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'evil_key'))
})

test('validateQuery enforces the numeric filter ranges', () => {
  assert.equal(validateQuery({ type_id: '0' }).ok, false) // min 1
  assert.equal(validateQuery({ type_id: '1' }).ok, true)
  assert.equal(validateQuery({ type_id: '4294967295' }).ok, true)
  assert.equal(validateQuery({ type_id: '4294967296' }).ok, false)
  assert.equal(validateQuery({ level: '9' }).ok, true)
  assert.equal(validateQuery({ level: '10' }).ok, false) // max 9
  assert.equal(validateQuery({ status: '1' }).ok, true)
  assert.equal(validateQuery({ status: '2' }).ok, false) // flag 0..1
  assert.equal(validateQuery({ has_points: '1' }).ok, true)
  assert.equal(validateQuery({ has_chapters: '0' }).ok, true)
  assert.equal(validateQuery({ check: '4' }).ok, true)
  assert.equal(validateQuery({ check: '5' }).ok, false)
  // leading zero rejected (strict uint)
  assert.equal(validateQuery({ type_id: '01' }).ok, false)
})

test('validateQuery enforces string lengths and pic enum', () => {
  assert.equal(validateQuery({ wd: 'y'.repeat(100) }).ok, true)
  assert.equal(validateQuery({ wd: 'y'.repeat(101) }).ok, false)
  assert.equal(validateQuery({ pic: 'empty' }).ok, true)
  assert.equal(validateQuery({ pic: 'external' }).ok, true)
  assert.equal(validateQuery({ pic: 'sync_failed' }).ok, true)
  assert.equal(validateQuery({ pic: 'bogus' }).ok, false)
})

test('validateQuery mirrors FormatCharGuard: rejects control/format chars, allows ZWNJ/ZWJ/SHY', () => {
  assert.equal(validateQuery({ wd: 'a\u0000b' }).ok, false) // NUL
  assert.equal(validateQuery({ wd: 'a\nb' }).ok, false) // LF
  assert.equal(validateQuery({ wd: 'a\u2028b' }).ok, false) // line separator
  assert.equal(validateQuery({ wd: 'a\u200Bb' }).ok, false) // zero-width space
  assert.equal(validateQuery({ wd: 'a\u202Eb' }).ok, false) // RLO bidi override
  assert.equal(validateQuery({ wd: 'a\uFEFFb' }).ok, false) // BOM
  // Explicitly allowed by v11 FormatCharGuard.
  assert.equal(validateQuery({ wd: 'a\u200Cb' }).ok, true) // ZWNJ
  assert.equal(validateQuery({ wd: 'a\u200Db' }).ok, true) // ZWJ
  assert.equal(validateQuery({ wd: 'a\u00ADb' }).ok, true) // SHY
})

test('buildQuery produces the full GET query for /admin/mangas', () => {
  const { ok, query, errors } = buildQuery({
    page: 2,
    perPage: 50,
    order: 'hits',
    repeat: true,
    filters: { wd: '测试', status: 1, type_id: 3, has_chapters: 1, recycle: true, pic: 'external' }
  })
  assert.equal(ok, true)
  assert.deepEqual(errors, [])
  assert.deepEqual(query, {
    page: 2,
    per_page: 50,
    order: 'hits',
    repeat: '1',
    wd: '测试',
    status: 1,
    type_id: 3,
    has_chapters: 1,
    recycle: '1',
    pic: 'external'
  })
})

test('buildQuery emits recycle as 1/0 strings, never booleans', () => {
  const on = buildQuery({ filters: { recycle: true } })
  const off = buildQuery({ filters: { recycle: false } })
  assert.equal(on.query.recycle, '1')
  assert.equal(off.query.recycle, '0')
  assert.notEqual(typeof on.query.recycle, 'boolean')
  assert.notEqual(typeof off.query.recycle, 'boolean')
})

test('buildQuery normalizes a string repeat "0" to wire "0", never truthy "1"', () => {
  assert.equal(buildQuery({ repeat: '0' }).query.repeat, '0')
  assert.equal(buildQuery({ repeat: '1' }).query.repeat, '1')
  assert.equal(buildQuery({ repeat: true }).query.repeat, '1')
  assert.equal(buildQuery({ repeat: false }).query.repeat, '0')
})

test('axios serializes the built query as recycle=1/0, not recycle=true/false', () => {
  const on = buildQuery({ filters: { recycle: true } }).query
  const off = buildQuery({ filters: { recycle: false } }).query
  const uriOn = axios.getUri({ url: '/admin/mangas', params: on })
  const uriOff = axios.getUri({ url: '/admin/mangas', params: off })
  assert.ok(uriOn.includes('recycle=1'), `expected recycle=1 in ${uriOn}`)
  assert.ok(uriOff.includes('recycle=0'), `expected recycle=0 in ${uriOff}`)
  assert.ok(!uriOn.includes('recycle=true'))
  assert.ok(!uriOff.includes('recycle=false'))
})

test('buildQuery omits empty filters', () => {
  const { ok, query } = buildQuery({
    filters: { wd: '', status: '', has_chapters: '' }
  })
  assert.equal(ok, true)
  assert.equal(query.wd, undefined)
  assert.equal(query.status, undefined)
  assert.equal(query.has_chapters, undefined)
})

test('buildQuery returns errors instead of a query for invalid input', () => {
  const { ok, query, errors } = buildQuery({ filters: { type_id: '0' } })
  assert.equal(ok, false)
  assert.equal(query, null)
  assert.ok(errors.length > 0)
})

test('buildQuery rejects unknown filter keys', () => {
  const { ok, errors } = buildQuery({ filters: { bogus: 1 } })
  assert.equal(ok, false)
  assert.ok(errors.some((e) => e.field === 'bogus'))
})

// ---- GVA envelope parsing (the management envelope) --------------------------

test('parseGvaListResponse parses the GVA success envelope', () => {
  const res = parseGvaListResponse(gvaPage(oneItem))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '测试漫画')
  assert.equal(res.items[0].chapter_count, 8)
  assert.deepEqual(res.pagination, { page: 1, per_page: 20, total: 1, total_pages: 1 })
})

test('parseGvaListResponse maps code===7 + 权限不足 (Casbin, HTTP 200) to forbidden', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
  assert.equal(res.httpStatus, 200)
})

test('parseGvaListResponse maps a machine-coded business error to its code', () => {
  const res = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseGvaListResponse maps a generic code===7 failure to error', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: '操作失败' }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'error')
  assert.equal(res.message, '操作失败')
})

test('parseGvaListResponse handles a raw axios response (body without code)', () => {
  const raw = { status: 200, data: { items: oneItem, pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } } }
  assert.equal(parseGvaListResponse(raw).ok, true)
  assert.equal(parseGvaListResponse({ status: 200, data: {} }).ok, false)
  assert.equal(parseGvaListResponse(null).code, 'invalid_response')
})

test('parseListData is strict: missing items/pagination are invalid, not empty success', () => {
  assert.equal(parseListData({ status: 'ok' }).ok, false) // v11 status envelope body alone is not a GVA payload
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true)
  assert.equal(parseListData({ items: [] }).ok, false) // missing pagination
  assert.equal(parseListData(null).ok, false)
})

test('parseHttpError maps the GVA error envelope (403 forbidden with machine code)', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, '权限不足')
  assert.equal(res.httpStatus, 403)
})

test('parseHttpError maps 401 JWT (data=null) to unauthorized with server msg', () => {
  const res = parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录或非法访问，请登录' } } })
  assert.equal(res.code, 'unauthorized')
  assert.equal(res.message, '未登录或非法访问，请登录')
})

test('parseHttpError maps 422 to validation_failed via machine code', () => {
  const res = parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } } })
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseHttpError maps 403 without machine code via HTTP status', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: {}, msg: '权限不足' } } })
  assert.equal(res.code, 'forbidden')
})

test('parseHttpError maps non-GVA bodies and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 404, data: 'not found' } }).code, 'http_404')
  assert.equal(parseHttpError({ response: { status: 422, data: {} } }).code, 'validation_failed')
  assert.equal(parseHttpError({}).code, 'network')
  assert.equal(parseHttpError({}).httpStatus, 0)
})

// ---- List state machine ------------------------------------------------------

test('list model transitions loading → success with items', async () => {
  const calls = []
  const model = createListModel({
    fetchPage: async (query) => {
      calls.push(query)
      return parseGvaListResponse(gvaPage(oneItem))
    }
  })
  assert.equal(model.state.phase, 'idle')
  const p = model.load()
  assert.equal(model.state.phase, 'loading')
  await p
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)
  assert.equal(model.state.pagination.total, 1)
  assert.deepEqual(calls[0], {
    page: 1,
    per_page: 20,
    order: 'updated_at',
    repeat: '0'
  })
})

test('list model transitions loading → empty for zero items', async () => {
  const model = createListModel({
    fetchPage: async () =>
      parseGvaListResponse(gvaOk({ items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }))
  })
  await model.load()
  assert.equal(model.state.phase, 'empty')
  assert.equal(model.state.items.length, 0)
})

test('list model maps a GVA forbidden result to the forbidden (permission) state', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps a thrown 403 rejection to forbidden', async () => {
  const model = createListModel({
    fetchPage: async () => {
      throw { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps other failures to the error state', async () => {
  const model = createListModel({
    fetchPage: async () => { throw {} }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'network')
})

test('list model surfaces invalid query as a validation error without calling fetch', async () => {
  let called = false
  const model = createListModel({ fetchPage: async () => { called = true } })
  model.setQuery({ filters: { type_id: '0' } })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('list model pagination keeps filters and changes page', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage(oneItem))
    }
  })
  model.setQuery({ filters: { wd: '测试' }, page: 1 })
  await model.load()
  model.setQuery({ page: 2 })
  await model.load()
  assert.equal(seen.length, 2)
  assert.equal(seen[1].page, 2)
  assert.equal(seen[1].wd, '测试')
})

// ---- Display helpers ---------------------------------------------------------

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})

test('statusLabel / picLabel / checkStateLabel / seoAiStatusLabel render human labels', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '禁用')
  assert.equal(statusLabel(99), '99')
  assert.equal(picLabel('empty'), '无图')
  assert.equal(picLabel('external'), '外链')
  assert.equal(picLabel('x'), 'x')
  assert.equal(checkStateLabel(0), '未审核')
  assert.equal(checkStateLabel(1), '通过')
  assert.equal(checkStateLabel(2), '检查失败')
  assert.equal(checkStateLabel(3), '已停用')
  assert.equal(checkStateLabel(4), '管理员停用')
  assert.equal(checkStateLabel(9), '9')
  assert.equal(seoAiStatusLabel(0), '无')
  assert.equal(seoAiStatusLabel(1), '已优化')
  assert.equal(seoAiStatusLabel(2), '降级')
  assert.equal(seoAiStatusLabel(9), '9')
})

test('CHECK_STATE / SEO_AI_STATUS machine codes match the v11 service', () => {
  assert.equal(CHECK_STATE.UNCHECKED, 0)
  assert.equal(CHECK_STATE.OK, 1)
  assert.equal(CHECK_STATE.FAILING, 2)
  assert.equal(CHECK_STATE.DISABLED, 3)
  assert.equal(CHECK_STATE.ADMIN_DISABLED, 4)
  assert.equal(SEO_AI_STATUS.NONE, 0)
  assert.equal(SEO_AI_STATUS.OPTIMIZED, 1)
  assert.equal(SEO_AI_STATUS.FALLBACK, 2)
})
