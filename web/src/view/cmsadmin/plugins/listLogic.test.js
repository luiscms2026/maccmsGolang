import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PLUGIN_STATUS,
  MAX_SEARCH_CODE_POINTS,
  OFFSET_MAX,
  LIMIT_MAX,
  VIEW_STATE,
  codePointLength,
  statusLabel,
  statusTagType,
  validateSearch,
  validateOffset,
  validateLimit,
  buildQuery,
  normalizeListResponse,
  classifyError,
  formatTimestamp
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

test('PLUGIN_STATUS uses the v11 0/1/2 lifecycle values', () => {
  assert.equal(PLUGIN_STATUS.NOT_INSTALLED, 0)
  assert.equal(PLUGIN_STATUS.INSTALLED, 1)
  assert.equal(PLUGIN_STATUS.ENABLED, 2)
})

test('statusLabel/statusTagType map the three states and fall back for unknown', () => {
  assert.equal(statusLabel(0), '未安装')
  assert.equal(statusLabel(1), '已安装')
  assert.equal(statusLabel(2), '已启用')
  assert.equal(statusTagType(0), 'info')
  assert.equal(statusTagType(1), 'warning')
  assert.equal(statusTagType(2), 'success')
  // Unknown status never crashes and is visibly flagged.
  assert.equal(statusLabel(9), '未知(9)')
  assert.equal(statusTagType(9), 'info')
})

test('codePointLength mirrors PHP mb_strlen (astral chars count as one)', () => {
  assert.equal(codePointLength(''), 0)
  assert.equal(codePointLength('abc'), 3)
  assert.equal(codePointLength('中文'), 2)
  assert.equal(codePointLength('😀'), 1) // surrogate pair = 1 code point
  assert.equal(codePointLength('a😀b'), 3)
})

test('validateSearch enforces the 100 code-point bound and string type', () => {
  assert.equal(validateSearch(null), null)
  assert.equal(validateSearch(undefined), null)
  assert.equal(validateSearch(''), null)
  assert.equal(validateSearch('x'.repeat(MAX_SEARCH_CODE_POINTS)), null)
  assert.ok(validateSearch('x'.repeat(MAX_SEARCH_CODE_POINTS + 1)))
  assert.ok(validateSearch(123)) // non-string rejected
  // 100 astral chars are exactly at the bound.
  assert.equal(validateSearch('😀'.repeat(MAX_SEARCH_CODE_POINTS)), null)
  assert.ok(validateSearch('😀'.repeat(MAX_SEARCH_CODE_POINTS + 1)))
})

test('validateOffset/validateLimit enforce the v11 intParam bounds', () => {
  assert.equal(validateOffset(0), null)
  assert.equal(validateOffset(OFFSET_MAX), null)
  assert.ok(validateOffset(OFFSET_MAX + 1))
  assert.ok(validateOffset(-1))
  assert.ok(validateOffset(1.5))

  assert.equal(validateLimit(0), null)
  assert.equal(validateLimit(LIMIT_MAX), null)
  assert.ok(validateLimit(LIMIT_MAX + 1))
  assert.ok(validateLimit(-1))
  assert.ok(validateLimit('10')) // string rejected (UI sends integers)
})

test('buildQuery derives offset/limit from page/pageSize per the contract', () => {
  const { params, errors } = buildQuery()
  assert.equal(errors.length, 0)
  assert.equal(params.offset, 0)
  assert.equal(params.limit, 10)
  assert.ok(!('search' in params))
  assert.ok(!('legacy_meta' in params))

  const p2 = buildQuery({ page: 2, pageSize: 20 })
  assert.equal(p2.errors.length, 0)
  assert.equal(p2.params.offset, 20)
  assert.equal(p2.params.limit, 20)
})

test('buildQuery includes search and legacy_meta only when requested', () => {
  const { params, errors } = buildQuery({
    search: '  kanju ',
    page: 1,
    pageSize: 50,
    legacyMeta: true
  })
  assert.equal(errors.length, 0)
  assert.equal(params.search, '  kanju ') // sent verbatim, server filters
  assert.equal(params.limit, 50)
  assert.equal(params.legacy_meta, 1)
})

test('buildQuery reports validation errors and refuses to emit params', () => {
  const long = buildQuery({ search: 'x'.repeat(MAX_SEARCH_CODE_POINTS + 1) })
  assert.ok(long.errors.some((e) => e.field === 'search'))
  assert.deepEqual(long.params, {}) // must not issue a broken request

  const badSize = buildQuery({ pageSize: LIMIT_MAX + 1 })
  assert.ok(badSize.errors.some((e) => e.field === 'pageSize'))
  assert.deepEqual(badSize.params, {})

  const badPage = buildQuery({ page: 0 })
  assert.ok(badPage.errors.some((e) => e.field === 'page'))
  assert.deepEqual(badPage.params, {})

  // page * pageSize exceeding OFFSET_MAX is caught as an offset error.
  const overflow = buildQuery({ page: OFFSET_MAX, pageSize: 100 })
  assert.ok(overflow.errors.some((e) => e.field === 'offset'))
  assert.deepEqual(overflow.params, {})
})

test('normalizeListResponse parses the { items, total, legacy_catalog } payload', () => {
  const payload = {
    items: [{ slug: 'kanjutheme', status: 0 }],
    total: 7,
    legacy_catalog: false
  }
  const view = normalizeListResponse(payload)
  assert.deepEqual(view.items, payload.items)
  assert.equal(view.total, 7)
  assert.equal(view.legacyCatalog, false)
})

test('normalizeListResponse is defensive without fabricating rows', () => {
  // Non-contract shape → empty list (caller surfaces empty/error state).
  assert.deepEqual(normalizeListResponse(undefined), {
    items: [],
    total: 0,
    legacyCatalog: false
  })
  assert.deepEqual(normalizeListResponse([]), {
    items: [],
    total: 0,
    legacyCatalog: false
  })
  // total falls back to the received length only when absent.
  const fallback = normalizeListResponse({ items: [{ slug: 'a' }, { slug: 'b' }] })
  assert.equal(fallback.total, 2)
  assert.equal(fallback.legacyCatalog, false)
  const legacy = normalizeListResponse({ items: [], total: 0, legacy_catalog: true })
  assert.equal(legacy.legacyCatalog, true)
})

test('classifyError maps 401/403 distinctly and everything else to error', () => {
  assert.equal(classifyError({ response: { status: 401 } }), VIEW_STATE.UNAUTHORIZED)
  assert.equal(classifyError({ response: { status: 403 } }), VIEW_STATE.FORBIDDEN)
  assert.equal(classifyError({ response: { status: 422 } }), VIEW_STATE.ERROR)
  assert.equal(classifyError({ response: { status: 500 } }), VIEW_STATE.ERROR)
  assert.equal(classifyError({}), VIEW_STATE.ERROR) // network failure
  assert.equal(classifyError(undefined), VIEW_STATE.ERROR)
})

test('formatTimestamp renders a stable label and handles null/invalid', () => {
  assert.equal(formatTimestamp(null), '-')
  assert.equal(formatTimestamp(undefined), '-')
  assert.equal(formatTimestamp(''), '-')
  assert.equal(formatTimestamp('not-a-date'), 'not-a-date')
  // A time without a zone designator is parsed as local time, so the label is
  // timezone-independent (display only, not part of the contract).
  assert.equal(formatTimestamp('2026-01-02T03:04:05'), '2026-01-02 03:04')
})
