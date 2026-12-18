import test from 'node:test'
import assert from 'node:assert/strict'

import {
  NAME_MAX,
  EN_MAX,
  PIC_MAX,
  SORT_MAX,
  SORT_MIN,
  WRITE_FIELDS,
  IMAGE_SCHEMES,
  STATUS_OPTIONS,
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  PAGE_MAX,
  PERMISSION_DENIED_MSG,
  validateCategoryField,
  validateCategoryDraft,
  buildCategoryPayload,
  buildListQuery,
  parseGvaListResponse,
  parseGvaCategoryResponse,
  parseGvaDeleteResponse,
  parseHttpError,
  normalizeCategoryItem,
  createListModel,
  statusLabel,
  statusTagType,
  formatErrorTitle,
  formatDeleteSuccess
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaPage = (items, pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }) =>
  gvaOk({ items, pagination })

const catItem = (over = {}) => ({
  id: 1,
  name: '央视',
  en: 'cctv',
  pic: 'https://example.com/a.png',
  sort: 0,
  status: 1,
  created_at: '2026-12-18 10:00:00',
  updated_at: '2026-12-18 11:00:00',
  ...over
})

// ---- Constants ---------------------------------------------------------------

test('contract constants mirror LiveCategoryService/category.Decode', () => {
  assert.equal(NAME_MAX, 100)
  assert.equal(EN_MAX, 100)
  assert.equal(PIC_MAX, 1024)
  assert.equal(SORT_MIN, 0)
  assert.equal(SORT_MAX, 65535)
  assert.deepEqual(WRITE_FIELDS, ['name', 'en', 'pic', 'sort', 'status'])
  assert.deepEqual(IMAGE_SCHEMES, ['http', 'https', 'mac'])
  assert.equal(STATUS_OPTIONS.length, 2)
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(PAGE_MAX, 1000000000)
})

// ---- Write field validation (name blank → 422 pre-check) ---------------------

test('validateCategoryField: name required and non-blank', () => {
  assert.equal(validateCategoryField('name', undefined).ok, false)
  assert.equal(validateCategoryField('name', null).ok, false)
  assert.equal(validateCategoryField('name', '').ok, false)
  assert.equal(validateCategoryField('name', '   ').ok, false)
  assert.equal(validateCategoryField('name', ' \t\n ').ok, false)
  assert.deepEqual(validateCategoryField('name', ' 央视 '), { ok: true, value: '央视' })
})

test('validateCategoryField: name rejects non-string / over-length / format chars', () => {
  assert.equal(validateCategoryField('name', 123).ok, false)
  assert.equal(validateCategoryField('name', 'x'.repeat(101)).ok, false)
  assert.equal(validateCategoryField('name', 'x'.repeat(100)).ok, true)
  assert.equal(validateCategoryField('name', 'a\u0000b').ok, false) // NUL
  assert.equal(validateCategoryField('name', 'a\u200Bb').ok, false) // zero-width space
  assert.equal(validateCategoryField('name', 'a\u200Cb').ok, true) // ZWNJ allowed
})

test('validateCategoryField: en optional, empty falls back (server slug)', () => {
  assert.deepEqual(validateCategoryField('en', undefined), { ok: true, value: '' })
  assert.deepEqual(validateCategoryField('en', ''), { ok: true, value: '' })
  assert.deepEqual(validateCategoryField('en', ' cctv '), { ok: true, value: 'cctv' })
  assert.equal(validateCategoryField('en', 'x'.repeat(101)).ok, false)
})

test('validateCategoryField: pic scheme whitelist http/https/mac', () => {
  assert.deepEqual(validateCategoryField('pic', undefined), { ok: true, value: '' })
  assert.deepEqual(validateCategoryField('pic', ''), { ok: true, value: '' })
  assert.equal(validateCategoryField('pic', 'https://a/b.png').ok, true)
  assert.equal(validateCategoryField('pic', 'mac://a/b.png').ok, true)
  assert.equal(validateCategoryField('pic', 'javascript:alert(1)').ok, false)
  assert.equal(validateCategoryField('pic', 'ftp://a/b.png').ok, false)
  assert.equal(validateCategoryField('pic', 'x'.repeat(1025)).ok, false)
})

test('validateCategoryField: sort strict uint 0..65535', () => {
  assert.deepEqual(validateCategoryField('sort', undefined), { ok: true, value: 0 })
  assert.deepEqual(validateCategoryField('sort', ''), { ok: true, value: 0 })
  assert.deepEqual(validateCategoryField('sort', 0), { ok: true, value: 0 })
  assert.deepEqual(validateCategoryField('sort', 65535), { ok: true, value: 65535 })
  assert.equal(validateCategoryField('sort', 65536).ok, false)
  assert.equal(validateCategoryField('sort', -1).ok, false)
  assert.equal(validateCategoryField('sort', '01').ok, false) // leading zero
  assert.equal(validateCategoryField('sort', 1.5).ok, false)
})

test('validateCategoryField: status only 0/1', () => {
  assert.deepEqual(validateCategoryField('status', undefined), { ok: true, value: 1 })
  assert.deepEqual(validateCategoryField('status', 0), { ok: true, value: 0 })
  assert.deepEqual(validateCategoryField('status', 1), { ok: true, value: 1 })
  assert.deepEqual(validateCategoryField('status', '0'), { ok: true, value: 0 })
  assert.equal(validateCategoryField('status', 2).ok, false)
  assert.equal(validateCategoryField('status', -1).ok, false)
  assert.equal(validateCategoryField('status', '01').ok, false)
})

test('validateCategoryField: unknown field rejected', () => {
  assert.equal(validateCategoryField('bogus', 1).ok, false)
})

// ---- Draft validation + payload building ------------------------------------

test('validateCategoryDraft rejects unknown keys (server would 422)', () => {
  const { ok, errors } = validateCategoryDraft({ name: 'x', mid: 1, hits: 2 })
  assert.equal(ok, false)
  assert.deepEqual(errors.map((e) => e.field), ['mid', 'hits'])
})

test('validateCategoryDraft requires name even when the key is absent', () => {
  const { ok, errors } = validateCategoryDraft({})
  assert.equal(ok, false)
  assert.ok(errors.some((e) => e.field === 'name'))
  assert.ok(errors.some((e) => e.message === '名称 必填'))

  const onlyEn = validateCategoryDraft({ en: 'cctv' })
  assert.equal(onlyEn.ok, false)
  assert.ok(onlyEn.errors.some((e) => e.field === 'name'))
})

test('buildCategoryPayload produces the strict 5-key whitelist payload', () => {
  const { ok, payload, errors } = buildCategoryPayload({
    name: ' 央视 ',
    en: ' cctv ',
    pic: 'https://a/b.png',
    sort: 3,
    status: 0
  })
  assert.equal(ok, true)
  assert.deepEqual(errors, [])
  assert.deepEqual(payload, {
    name: '央视',
    en: 'cctv',
    pic: 'https://a/b.png',
    sort: 3,
    status: 0
  })
})

test('buildCategoryPayload applies create defaults (sort=0, status=1, en/pic empty)', () => {
  const { ok, payload } = buildCategoryPayload({ name: '卫视' })
  assert.equal(ok, true)
  assert.deepEqual(payload, { name: '卫视', en: '', pic: '', sort: 0, status: 1 })
})

test('buildCategoryPayload rejects blank name (name blank → 422)', () => {
  const { ok, payload, errors } = buildCategoryPayload({ name: '   ' })
  assert.equal(ok, false)
  assert.equal(payload, null)
  assert.ok(errors.some((e) => e.field === 'name'))
})

test('buildCategoryPayload rejects a missing name key (no undefined name leaked)', () => {
  const { ok, payload, errors } = buildCategoryPayload({})
  assert.equal(ok, false)
  assert.equal(payload, null)
  assert.ok(errors.some((e) => e.field === 'name'))
})

// ---- List query building -----------------------------------------------------

test('buildListQuery normalizes page/per_page to wire form', () => {
  assert.deepEqual(buildListQuery(2, 50), { page: 2, per_page: 50 })
  assert.deepEqual(buildListQuery(undefined, undefined), { page: 1, per_page: 20 })
  assert.deepEqual(buildListQuery(0, 9999), { page: 1, per_page: 20 })
  assert.deepEqual(buildListQuery('x', 'y'), { page: 1, per_page: 20 })
})

// ---- GVA envelope parsing ----------------------------------------------------

test('parseGvaListResponse parses the success list envelope', () => {
  const res = parseGvaListResponse(gvaPage([catItem()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].name, '央视')
  assert.deepEqual(res.pagination, { page: 1, per_page: 20, total: 1, total_pages: 1 })
})

test('parseGvaListResponse whitelists category fields via normalizeCategoryItem', () => {
  const res = parseGvaListResponse(gvaPage([{ ...catItem(), bogus: 'x', hits: 999 }]))
  const item = res.items[0]
  assert.equal(item.bogus, undefined)
  assert.equal(item.hits, undefined)
  assert.deepEqual(Object.keys(item).sort(), [
    'created_at',
    'en',
    'id',
    'name',
    'pic',
    'sort',
    'status',
    'updated_at'
  ])
})

test('parseGvaListResponse is strict on missing items/pagination', () => {
  assert.equal(parseGvaListResponse(gvaOk({})).ok, false)
  assert.equal(parseGvaListResponse(gvaOk({ items: 'x', pagination: {} })).ok, false)
  assert.equal(parseGvaListResponse(gvaOk({ items: [], pagination: {} })).ok, true)
})

test('parseGvaListResponse maps code===7 + 权限不足 (Casbin, HTTP 200) to forbidden', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
})

test('parseGvaCategoryResponse parses a detail/create/update payload', () => {
  const res = parseGvaCategoryResponse(gvaOk(catItem()))
  assert.equal(res.ok, true)
  assert.equal(res.category.id, 1)
  assert.equal(res.category.name, '央视')
  assert.equal(res.category.status, 1)
})

test('parseGvaCategoryResponse rejects a non-object data', () => {
  assert.equal(parseGvaCategoryResponse(gvaOk([catItem()])).ok, false)
  assert.equal(parseGvaCategoryResponse(gvaOk(null)).ok, false)
})

test('parseGvaDeleteResponse surfaces the moved channel count', () => {
  assert.deepEqual(parseGvaDeleteResponse(gvaOk({ moved: 5 })), { ok: true, moved: 5 })
  assert.deepEqual(parseGvaDeleteResponse(gvaOk({ moved: 0 })), { ok: true, moved: 0 })
  assert.equal(parseGvaDeleteResponse(gvaOk({})).ok, true) // moved defaults to 0
})

test('parseHttpError maps GVA error envelope machine codes', () => {
  const forbidden = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  assert.equal(forbidden.code, 'forbidden')
  assert.equal(forbidden.httpStatus, 403)

  const validation = parseHttpError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } } })
  assert.equal(validation.code, 'validation_failed')
  assert.equal(validation.httpStatus, 422)

  const notFound = parseHttpError({ response: { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '请求的资源不存在' } } })
  assert.equal(notFound.code, 'not_found')
  assert.equal(notFound.httpStatus, 404)

  const unauthorized = parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录或身份无效' } } })
  assert.equal(unauthorized.code, 'unauthorized')
})

test('parseHttpError maps network failures', () => {
  assert.equal(parseHttpError({}).code, 'network')
  assert.equal(parseHttpError({}).httpStatus, 0)
})

// ---- List state machine ------------------------------------------------------

test('list model transitions loading → success with items', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse(gvaPage([catItem()]))
  })
  assert.equal(model.state.phase, 'idle')
  const p = model.load()
  assert.equal(model.state.phase, 'loading')
  await p
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)
})

test('list model transitions to empty for zero items', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse(gvaOk({ items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }))
  })
  await model.load()
  assert.equal(model.state.phase, 'empty')
})

test('list model maps forbidden to the forbidden state', async () => {
  const model = createListModel({
    fetchPage: async () => parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps a thrown 422 to the error state', async () => {
  const model = createListModel({
    fetchPage: async () => {
      throw { response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'validation_failed')
})

test('list model pagination changes page while keeping query shape', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage([catItem()]))
    }
  })
  await model.load()
  model.setQuery({ page: 2 })
  await model.load()
  assert.equal(seen.length, 2)
  assert.deepEqual(seen[0], { page: 1, per_page: 20 })
  assert.deepEqual(seen[1], { page: 2, per_page: 20 })
})

test('list model forwards a changed perPage as per_page (size-change regression)', async () => {
  const seen = []
  const model = createListModel({
    fetchPage: async (q) => {
      seen.push(q)
      return parseGvaListResponse(gvaPage([catItem()]))
    }
  })
  model.setQuery({ page: 1, perPage: 50 })
  await model.load()
  assert.equal(seen.length, 1)
  assert.deepEqual(seen[0], { page: 1, per_page: 50 })
})

// ---- Display helpers ---------------------------------------------------------

test('statusLabel / statusTagType render human labels', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '停用')
  assert.equal(statusLabel(99), '99')
  assert.equal(statusTagType(1), 'success')
  assert.equal(statusTagType(0), 'info')
})

test('formatErrorTitle renders the GVA msg and a fallback (no trace_id)', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle(null), '加载失败')
})

test('formatDeleteSuccess surfaces the moved channel count', () => {
  assert.equal(formatDeleteSuccess(5), '删除成功，已将 5 个频道移至未分类')
  assert.equal(formatDeleteSuccess(1), '删除成功，已将 1 个频道移至未分类')
  assert.equal(formatDeleteSuccess(0), '删除成功')
})

test('normalizeCategoryItem normalizes types defensively', () => {
  const item = normalizeCategoryItem({ id: '7', name: 123, sort: '3', status: '1', created_at: null })
  assert.equal(item.id, 7)
  assert.equal(item.name, '123')
  assert.equal(item.sort, 3)
  assert.equal(item.status, 1)
  assert.equal(item.created_at, '')
})
