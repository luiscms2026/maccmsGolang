import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  MAX_PAGE,
  MAX_ID,
  STATUS_OPTIONS,
  IS_LOCKED_OPTIONS,
  LEVEL_OPTIONS,
  PROTOCOLS,
  URL_SCHEMES,
  IMAGE_SCHEMES,
  TOP_LEVEL_KEYS,
  I18N_FIELDS,
  BATCH_SET_KEYS,
  MAX_URLS,
  MAX_URL_SORT,
  MAX_BATCH_IDS,
  PERMISSION_DENIED_MSG,
  liveFilterFields,
  parseUint,
  parseString,
  hasDisallowedChar,
  urlSchemeAllowed,
  normalizeFilters,
  buildListQuery,
  parseGvaResponse,
  parseHttpError,
  parseListData,
  buildChannelPayload,
  validateUrls,
  validateI18n,
  buildDeletePayload,
  buildBatchPayload,
  createListModel,
  parseDeletedCount,
  parseBatchResult,
  statusLabel,
  statusTagType,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })
const gvaErr = (error, msg = '操作失败') => ({ code: 7, data: { error }, msg })

// ---- Contract constants -----------------------------------------------------

test('contract constants mirror LiveService / LiveListValidate', () => {
  assert.equal(DEFAULT_PAGE, 1)
  assert.equal(DEFAULT_PER_PAGE, 20)
  assert.equal(MAX_PER_PAGE, 100)
  assert.equal(MAX_PAGE, 1000000000)
  assert.equal(MAX_ID, 4294967295)
  assert.equal(MAX_URLS, 50)
  assert.equal(MAX_URL_SORT, 255)
  assert.equal(MAX_BATCH_IDS, 1000)
  assert.deepEqual(PROTOCOLS, ['hls', 'flv', 'rtmp'])
  assert.deepEqual(URL_SCHEMES, ['http', 'https', 'rtmp'])
  assert.deepEqual(IMAGE_SCHEMES, ['http', 'https', 'mac'])
  assert.deepEqual(TOP_LEVEL_KEYS, [
    'cate_id', 'name', 'sub', 'en', 'pic', 'status', 'is_locked', 'sort',
    'level', 'blurb', 'content', 'urls', 'i18n'
  ])
  assert.deepEqual(I18N_FIELDS, ['name', 'sub', 'blurb', 'content'])
  assert.deepEqual(BATCH_SET_KEYS, ['status', 'is_locked', 'sort', 'cate_id'])
  assert.equal(STATUS_OPTIONS.length, 2)
  assert.equal(IS_LOCKED_OPTIONS.length, 2)
  assert.equal(LEVEL_OPTIONS.length, 10)
  assert.deepEqual(liveFilterFields.map((f) => f.key), ['cate_id', 'status', 'wd'])
})

// ---- Primitive parsers ------------------------------------------------------

test('parseUint mirrors strict-uint rule (leading zero / range)', () => {
  assert.equal(parseUint('3', 1, 100), 3)
  assert.equal(parseUint(3, 1, 100), 3)
  assert.equal(parseUint('0', 0, 1), 0)
  assert.equal(parseUint('', 0, 1), null)
  assert.equal(parseUint('01', 0, 1), undefined)
  assert.equal(parseUint('-1', 0, 1), undefined)
  assert.equal(parseUint('2', 0, 1), undefined)
})

test('parseString trims, caps runes and rejects format/control chars', () => {
  assert.equal(parseString(' 测试 ', 100), '测试')
  assert.equal(parseString('', 100), '')
  assert.equal(parseString('', 100, false), undefined)
  assert.equal(parseString('x'.repeat(255), 255), 'x'.repeat(255))
  assert.equal(parseString('x'.repeat(256), 255), undefined)
  assert.equal(parseString('a\u200Bb', 100), undefined) // zero-width space
})

test('hasDisallowedChar rejects controls/bidi, allows ZWNJ/ZWJ/SHY', () => {
  assert.equal(hasDisallowedChar('a\nb'), true)
  assert.equal(hasDisallowedChar('a\u202Eb'), true)
  assert.equal(hasDisallowedChar('a\u200Cb'), false)
  assert.equal(hasDisallowedChar('a\u200Db'), false)
  assert.equal(hasDisallowedChar('a\u00ADb'), false)
})

test('urlSchemeAllowed mirrors UrlSchemeGuard (no scheme allowed; dirty scheme rejected)', () => {
  assert.equal(urlSchemeAllowed('https://e/1.m3u8', URL_SCHEMES), true)
  assert.equal(urlSchemeAllowed('http://e/1.m3u8', URL_SCHEMES), true)
  assert.equal(urlSchemeAllowed('rtmp://e/1', URL_SCHEMES), true)
  assert.equal(urlSchemeAllowed('//e/1.m3u8', URL_SCHEMES), true)
  assert.equal(urlSchemeAllowed('1.m3u8', URL_SCHEMES), true)
  assert.equal(urlSchemeAllowed('javascript:alert(1)', URL_SCHEMES), false)
  assert.equal(urlSchemeAllowed('javascript%3Aalert(1)', URL_SCHEMES), false)
  assert.equal(urlSchemeAllowed('ftp://e/1', URL_SCHEMES), false)
  assert.equal(urlSchemeAllowed('data:text/html,x', URL_SCHEMES), false)
})

// ---- List query building ----------------------------------------------------

test('buildListQuery produces the GET query for /admin/lives', () => {
  const { ok, query, errors } = buildListQuery({
    page: 2,
    perPage: 50,
    filters: { wd: '央视', cate_id: 3, status: 1 }
  })
  assert.equal(ok, true)
  assert.deepEqual(errors, [])
  assert.deepEqual(query, { page: 2, per_page: 50, wd: '央视', cate_id: 3, status: 1 })
})

test('buildListQuery omits empty filters and rejects unknown keys', () => {
  const { ok, query } = buildListQuery({ filters: { wd: '', cate_id: '', status: '' } })
  assert.equal(ok, true)
  assert.deepEqual(query, { page: 1, per_page: 20 })

  const bad = buildListQuery({ filters: { bogus: 1 } })
  assert.equal(bad.ok, false)
  assert.ok(bad.errors.some((e) => e.field === 'bogus'))
})

test('buildListQuery enforces cate_id/status ranges', () => {
  assert.equal(buildListQuery({ filters: { status: 2 } }).ok, false)
  assert.equal(buildListQuery({ filters: { status: 1 } }).ok, true)
  assert.equal(buildListQuery({ filters: { cate_id: '01' } }).ok, false)
  assert.equal(buildListQuery({ filters: { cate_id: '0' } }).ok, true)
  assert.equal(buildListQuery({ filters: { wd: 'x'.repeat(101) } }).ok, false)
})

test('normalizeFilters drops empty values and rejects unknown keys', () => {
  const { filters, errors } = normalizeFilters({ wd: ' 测试 ', status: 1, bogus: 1 })
  assert.deepEqual(errors.map((e) => e.field), ['bogus'])
  assert.deepEqual(filters, { wd: '测试', status: 1 })
})

// ---- GVA envelope parsing ---------------------------------------------------

test('parseGvaResponse parses success envelope and returns data', () => {
  const res = parseGvaResponse(gvaOk({ deleted: 1 }))
  assert.equal(res.ok, true)
  assert.deepEqual(res.data, { deleted: 1 })
})

test('parseGvaResponse maps code===7 + 权限不足 (Casbin HTTP 200) to forbidden', () => {
  const res = parseGvaResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
})

test('parseGvaResponse maps a machine-coded error to its code', () => {
  assert.equal(parseGvaResponse(gvaErr('validation_failed'), 200).code, 'validation_failed')
  assert.equal(parseGvaResponse(gvaErr('not_found'), 200).code, 'not_found')
})

test('parseHttpError maps 422/404/403/401 via machine code and HTTP status', () => {
  const e422 = parseHttpError({
    response: { status: 422, data: { code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' } }
  })
  assert.equal(e422.code, 'validation_failed')
  const e404 = parseHttpError({
    response: { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '请求的资源不存在' } }
  })
  assert.equal(e404.code, 'not_found')
  const e403 = parseHttpError({
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
  })
  assert.equal(e403.code, 'forbidden')
  const e401 = parseHttpError({
    response: { status: 401, data: { code: 7, data: null, msg: '未登录或身份无效' } }
  })
  assert.equal(e401.code, 'unauthorized')
  assert.equal(parseHttpError({}).code, 'network')
})

test('parseListData is strict: missing items/pagination are invalid', () => {
  assert.equal(parseListData({ items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }).ok, true)
  assert.equal(parseListData({ items: 'x', pagination: {} }).ok, false)
  assert.equal(parseListData({ items: [] }).ok, false)
})

// ---- Channel write payload (form) -------------------------------------------

test('buildChannelPayload requires cate_id (缺 cate_id → validation error)', () => {
  const res = buildChannelPayload({ name: '央视', urls: [], i18n: [] })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'cate_id'))
})

test('buildChannelPayload rejects a dirty protocol (脏协议 → error)', () => {
  const res = buildChannelPayload({
    cate_id: 1,
    name: '央视',
    urls: [{ sort: 1, quality: '标清', protocol: 'dash', url: 'https://e/1.m3u8' }],
    i18n: []
  })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'urls[0].protocol'))
})

test('buildChannelPayload builds the full whitelist payload', () => {
  const res = buildChannelPayload({
    cate_id: 3,
    name: '央视一套',
    sub: 'CCTV-1',
    en: 'cctv1',
    pic: 'https://e/pic.jpg',
    status: 1,
    is_locked: 0,
    sort: 5,
    level: 2,
    blurb: '简介',
    content: '<p>正文</p>',
    urls: [{ sort: 1, quality: '标清', protocol: 'hls', url: 'https://e/1.m3u8' }],
    i18n: [{ lang: 'en', name: 'CCTV-1', sub: '', blurb: '', content: '' }]
  })
  assert.equal(res.ok, true)
  assert.deepEqual(res.payload, {
    cate_id: 3,
    name: '央视一套',
    sub: 'CCTV-1',
    en: 'cctv1',
    pic: 'https://e/pic.jpg',
    status: 1,
    is_locked: 0,
    sort: 5,
    level: 2,
    blurb: '简介',
    content: '<p>正文</p>',
    urls: [{ sort: 1, quality: '标清', protocol: 'hls', url: 'https://e/1.m3u8' }],
    i18n: { en: { name: 'CCTV-1', sub: '', blurb: '', content: '' } }
  })
})

test('buildChannelPayload requires a non-blank name', () => {
  const res = buildChannelPayload({ cate_id: 1, name: '  ', urls: [], i18n: [] })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'name'))
})

test('validateUrls preserves explicit sorts and omits missing ones (保号)', () => {
  const res = validateUrls([
    { sort: 1, quality: '标清', protocol: 'hls', url: 'https://e/1.m3u8' },
    { sort: 3, quality: '高清', protocol: 'flv', url: 'https://e/3.flv' },
    { quality: '超清', protocol: 'rtmp', url: 'rtmp://e/7' }
  ])
  assert.equal(res.ok, true)
  assert.deepEqual(res.urls.map((u) => u.sort), [1, 3, undefined])
  // the missing-sort row carries no `sort` key at all (server allocates it)
  assert.equal(Object.prototype.hasOwnProperty.call(res.urls[2], 'sort'), false)
})

test('validateUrls rejects >50 entries, duplicate sort, out-of-range sort', () => {
  const many = Array.from({ length: 51 }, () => ({
    quality: 'q', protocol: 'hls', url: 'https://e/x'
  }))
  assert.equal(validateUrls(many).ok, false)

  const dup = validateUrls([
    { sort: 1, quality: 'q', protocol: 'hls', url: 'https://e/1' },
    { sort: 1, quality: 'q', protocol: 'hls', url: 'https://e/2' }
  ])
  assert.equal(dup.ok, false)

  const range = validateUrls([{ sort: 256, quality: 'q', protocol: 'hls', url: 'https://e/1' }])
  assert.equal(range.ok, false)

  const zero = validateUrls([{ sort: 0, quality: 'q', protocol: 'hls', url: 'https://e/1' }])
  assert.equal(zero.ok, false)
})

test('validateUrls rejects missing quality or url and bad scheme', () => {
  assert.equal(validateUrls([{ protocol: 'hls', url: 'https://e/1' }]).ok, false)
  assert.equal(validateUrls([{ quality: 'q', protocol: 'hls' }]).ok, false)
  assert.equal(
    validateUrls([{ quality: 'q', protocol: 'hls', url: 'javascript:alert(1)' }]).ok,
    false
  )
})

test('validateI18n converts a flat list to the lang map and whitelists fields', () => {
  const res = validateI18n([
    { lang: 'en', name: 'CCTV-1', sub: 's', blurb: 'b', content: 'c' }
  ])
  assert.equal(res.ok, true)
  assert.deepEqual(res.i18n, { en: { name: 'CCTV-1', sub: 's', blurb: 'b', content: 'c' } })
  assert.equal(validateI18n([{ name: 'x' }]).ok, false) // missing lang
})

test('validateI18n emits {lang:null} for translations removed from the form', () => {
  // P1 regression: the backend i18n contract is keep-if-absent with null as
  // the explicit delete channel. Removing a language row in the form must
  // surface as {lang: null}, or the backend silently keeps the translation
  // while the page reports 保存成功.
  const res = validateI18n(
    [{ lang: 'en', name: 'CCTV-1', sub: '', blurb: '', content: '' }],
    ['en', 'ja']
  )
  assert.equal(res.ok, true)
  assert.deepEqual(res.i18n, {
    en: { name: 'CCTV-1', sub: '', blurb: '', content: '' },
    ja: null
  })
})

test('validateI18n without originalLangs never emits null (create path)', () => {
  const res = validateI18n([{ lang: 'en', name: 'x', sub: '', blurb: '', content: '' }])
  assert.equal(res.ok, true)
  assert.deepEqual(res.i18n, { en: { name: 'x', sub: '', blurb: '', content: '' } })
})

test('buildChannelPayload deletes a removed translation and keeps an edited one', () => {
  const res = buildChannelPayload(
    {
      cate_id: 1,
      name: '央视',
      urls: [],
      i18n: [{ lang: 'en', name: 'CCTV', sub: '', blurb: '', content: 'ok' }]
    },
    ['en', 'ja']
  )
  assert.equal(res.ok, true)
  assert.deepEqual(res.payload.i18n, {
    en: { name: 'CCTV', sub: '', blurb: '', content: 'ok' },
    ja: null
  })
})

// ---- Delete / batch payloads ------------------------------------------------

test('buildDeletePayload builds {ids} and rejects empty/invalid lists', () => {
  assert.deepEqual(buildDeletePayload([1, 2]).payload, { ids: [1, 2] })
  assert.equal(buildDeletePayload([]).ok, false)
  assert.equal(buildDeletePayload([0]).ok, false)
  assert.equal(buildDeletePayload(['01']).ok, false)
})

test('parseDeletedCount surfaces the actually-deleted count (含未命中)', () => {
  // The server deletes only the ids that exist and returns that count; the
  // page must show it, not the requested id count.
  assert.equal(parseDeletedCount({ deleted: 1 }), 1)
  assert.equal(parseDeletedCount({ deleted: 0 }), 0)
  assert.equal(parseDeletedCount({}), null)
})

test('buildBatchPayload builds {ids, set} and validates the set', () => {
  assert.deepEqual(buildBatchPayload([1, 2], { status: 1 }).payload, {
    ids: [1, 2],
    set: { status: 1 }
  })
  assert.equal(buildBatchPayload([1], {}).ok, false) // empty set
  assert.equal(buildBatchPayload([1], { bogus: 1 }).ok, false)
  assert.equal(buildBatchPayload([1], { cate_id: 0 }).ok, false) // cate_id must be > 0
  assert.equal(buildBatchPayload([1], { cate_id: 3 }).ok, true)
})

test('parseBatchResult extracts matched/updated', () => {
  assert.deepEqual(parseBatchResult({ matched: 3, updated: 3, skipped: 0 }), { matched: 3, updated: 3 })
  assert.equal(parseBatchResult(null), null)
})

// ---- List state machine ------------------------------------------------------

test('list model transitions loading → success with items', async () => {
  const calls = []
  const model = createListModel({
    fetchPage: async (query) => {
      calls.push(query)
      return { ok: true, items: [{ id: 1, name: '央视' }], pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 } }
    }
  })
  assert.equal(model.state.phase, 'idle')
  const p = model.load()
  assert.equal(model.state.phase, 'loading')
  await p
  assert.equal(model.state.phase, 'success')
  assert.deepEqual(calls[0], { page: 1, per_page: 20 })
})

test('list model maps forbidden/validation/network failures', async () => {
  const forbidden = createListModel({
    fetchPage: async () => ({ ok: false, code: 'forbidden', message: PERMISSION_DENIED_MSG, httpStatus: 200 })
  })
  await forbidden.load()
  assert.equal(forbidden.state.phase, 'forbidden')

  const invalid = createListModel({ fetchPage: async () => { throw {} } })
  invalid.setQuery({ filters: { status: 2 } })
  await invalid.load()
  assert.equal(invalid.state.phase, 'error')
  assert.equal(invalid.state.error.code, 'validation_failed')
})

// ---- Display helpers ---------------------------------------------------------

test('statusLabel / statusTagType / formatErrorTitle', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '停用')
  assert.equal(statusTagType(1), 'success')
  assert.equal(statusTagType(0), 'info')
  assert.equal(formatErrorTitle({ message: '参数校验失败' }), '参数校验失败')
  assert.equal(formatErrorTitle(null), '加载失败')
})
