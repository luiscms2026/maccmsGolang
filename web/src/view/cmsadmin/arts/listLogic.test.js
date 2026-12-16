import test from 'node:test'
import assert from 'node:assert/strict'

import {
  ORDER_VALUES,
  PIC_FILTERS,
  DEFAULT_ORDER,
  DEFAULT_PER_PAGE,
  CHECK_STATE,
  SEO_AI_STATUS,
  buildQuery,
  normalizePage,
  classifyError,
  classifyState,
  hasDisallowedChar
} from './listLogic.js'

// Synthetic only — no real credentials, no network, no store.

test('ORDER_VALUES / PIC_FILTERS mirror the v11 contract', () => {
  assert.deepEqual(ORDER_VALUES, [
    'updated_at',
    'id',
    'hits',
    'hits_day',
    'hits_week',
    'hits_month'
  ])
  assert.deepEqual(PIC_FILTERS, ['empty', 'external', 'sync_failed'])
  assert.equal(DEFAULT_ORDER, 'updated_at')
  assert.equal(DEFAULT_PER_PAGE, 20)
})

test('buildQuery with no input emits the default page/per_page/order only', () => {
  const { params, errors } = buildQuery({})
  assert.equal(errors.length, 0)
  assert.deepEqual(params, { page: 1, per_page: 20, order: 'updated_at' })
})

test('buildQuery serializes a full filter set into contract query keys', () => {
  const { params, errors } = buildQuery({
    page: 3,
    perPage: 50,
    order: 'hits',
    repeat: true,
    recycle: '1',
    typeId: 7,
    level: 2,
    status: 1,
    isLocked: 0,
    hasPoints: 1,
    check: 3,
    pic: 'external',
    wd: '  修真  '
  })
  assert.equal(errors.length, 0)
  assert.deepEqual(params, {
    page: 3,
    per_page: 50,
    order: 'hits',
    repeat: '1',
    recycle: '1',
    type_id: 7,
    level: 2,
    status: 1,
    is_locked: 0,
    has_points: 1,
    check: 3,
    pic: 'external',
    wd: '修真'
  })
})

test('buildQuery omits empty filters so server defaults apply', () => {
  const { params, errors } = buildQuery({
    typeId: null,
    level: '',
    status: '',
    isLocked: null,
    hasPoints: null,
    check: null,
    pic: '',
    wd: '   ',
    repeat: false,
    recycle: false
  })
  assert.equal(errors.length, 0)
  assert.deepEqual(params, { page: 1, per_page: 20, order: 'updated_at' })
})

test('buildQuery accepts string digits and 0 values for bounded filters', () => {
  const { params, errors } = buildQuery({
    level: '0',
    status: '0',
    isLocked: '0',
    hasPoints: '0',
    check: '0',
    typeId: '1'
  })
  assert.equal(errors.length, 0)
  assert.deepEqual(params, {
    page: 1,
    per_page: 20,
    order: 'updated_at',
    level: 0,
    status: 0,
    is_locked: 0,
    has_points: 0,
    check: 0,
    type_id: 1
  })
})

test('buildQuery rejects out-of-range and malformed page/per_page/order', () => {
  assert.ok(buildQuery({ page: 0 }).errors.some((e) => e.field === 'page'))
  assert.ok(buildQuery({ page: -1 }).errors.some((e) => e.field === 'page'))
  assert.ok(buildQuery({ page: 1.5 }).errors.some((e) => e.field === 'page'))
  assert.ok(buildQuery({ perPage: 0 }).errors.some((e) => e.field === 'per_page'))
  assert.ok(buildQuery({ perPage: 101 }).errors.some((e) => e.field === 'per_page'))
  assert.ok(buildQuery({ order: 'name' }).errors.some((e) => e.field === 'order'))
})

test('buildQuery rejects invalid repeat/recycle flags', () => {
  assert.ok(buildQuery({ repeat: '2' }).errors.some((e) => e.field === 'repeat'))
  assert.ok(buildQuery({ recycle: 'yes' }).errors.some((e) => e.field === 'recycle'))
})

test('buildQuery rejects filter values outside their v11 bounds', () => {
  assert.ok(buildQuery({ typeId: 0 }).errors.some((e) => e.field === 'type_id'))
  assert.ok(buildQuery({ typeId: 4294967296 }).errors.some((e) => e.field === 'type_id'))
  assert.ok(buildQuery({ level: 10 }).errors.some((e) => e.field === 'level'))
  assert.ok(buildQuery({ status: 2 }).errors.some((e) => e.field === 'status'))
  assert.ok(buildQuery({ isLocked: 2 }).errors.some((e) => e.field === 'is_locked'))
  assert.ok(buildQuery({ hasPoints: 2 }).errors.some((e) => e.field === 'has_points'))
  assert.ok(buildQuery({ check: 5 }).errors.some((e) => e.field === 'check'))
  assert.ok(buildQuery({ pic: 'missing' }).errors.some((e) => e.field === 'pic'))
  assert.ok(buildQuery({ level: 1.5 }).errors.some((e) => e.field === 'level'))
})

test('buildQuery rejects unknown order even when default is otherwise fine', () => {
  const { params, errors } = buildQuery({ order: 'updated_at' })
  assert.equal(errors.length, 0)
  assert.equal(params.order, 'updated_at')
  const bad = buildQuery({ order: 'created_at' })
  assert.ok(bad.errors.some((e) => e.field === 'order'))
})

test('hasDisallowedChar mirrors FormatCharGuard (control/format chars)', () => {
  assert.equal(hasDisallowedChar('正常文本'), false)
  assert.equal(hasDisallowedChar('a\tb'), true) // tab
  assert.equal(hasDisallowedChar('a\nb'), true) // newline
  assert.equal(hasDisallowedChar('a\u0000b'), true) // NUL
  assert.equal(hasDisallowedChar('a\u007Fb'), true) // DEL
  assert.equal(hasDisallowedChar('a\u2028b'), true) // line separator
  assert.equal(hasDisallowedChar('a\u2029b'), true) // paragraph separator
  assert.equal(hasDisallowedChar('a\u200Bb'), true) // zero-width space (Cf)
  assert.equal(hasDisallowedChar('a\u202Eb'), true) // RLO (Cf)
  // Explicitly allowed Cf chars (ZWNJ / ZWJ / soft hyphen).
  assert.equal(hasDisallowedChar('a\u200Cb'), false)
  assert.equal(hasDisallowedChar('a\u200Db'), false)
  assert.equal(hasDisallowedChar('a\u00ADb'), false)
  assert.equal(hasDisallowedChar(123), true)
})

test('buildQuery rejects wd with control chars and over-length keywords', () => {
  assert.ok(buildQuery({ wd: 'a\nb' }).errors.some((e) => e.field === 'wd'))
  assert.ok(buildQuery({ wd: 'x\u200By' }).errors.some((e) => e.field === 'wd'))
  const long = 'x'.repeat(101)
  assert.ok(buildQuery({ wd: long }).errors.some((e) => e.field === 'wd'))
  // 100 chars is the boundary, accepted.
  const exact = 'x'.repeat(100)
  const ok = buildQuery({ wd: exact })
  assert.equal(ok.errors.length, 0)
  assert.equal(ok.params.wd, exact)
})

test('normalizePage maps {items, pagination} to a stable page shape', () => {
  const data = {
    items: [{ id: 1, name: '文章A' }, { id: 2, name: '文章B' }],
    pagination: { page: 2, per_page: 20, total: 42, total_pages: 3 }
  }
  const p = normalizePage(data)
  assert.equal(p.items.length, 2)
  assert.equal(p.total, 42)
  assert.equal(p.page, 2)
  assert.equal(p.perPage, 20)
  assert.equal(p.totalPages, 3)
})

test('normalizePage degrades gracefully on missing payload', () => {
  const p = normalizePage(undefined)
  assert.deepEqual(p.items, [])
  assert.equal(p.total, 0)
  const q = normalizePage({ items: [], pagination: { page: 1, per_page: 20, total: 0 } })
  assert.deepEqual(q.items, [])
  assert.equal(q.total, 0)
  assert.equal(q.totalPages, 0)
})

test('normalizePage derives total_pages from total/per_page when absent', () => {
  const p = normalizePage({ items: [], pagination: { page: 1, per_page: 20, total: 45 } })
  assert.equal(p.totalPages, 3)
})

test('classifyError maps statuses and machine codes to UI kinds', () => {
  assert.equal(classifyError({ response: { status: 401, data: {} } }).kind, 'auth')
  assert.equal(
    classifyError({ response: { status: 403, data: { data: { error: 'forbidden' } } } }).kind,
    'permission'
  )
  assert.equal(
    classifyError({ response: { status: 200, data: { code: 7, data: { error: 'forbidden' } } } }).kind,
    'permission'
  )
  assert.equal(
    classifyError({ response: { status: 422, data: { data: { error: 'validation_failed' } } } }).kind,
    'validation'
  )
  assert.equal(classifyError({ response: { status: 500, data: {} } }).kind, 'error')
  assert.equal(classifyError(new Error('network down')).kind, 'error')
})

test('classifyState drives loading/permission/auth/error/empty/ready', () => {
  assert.equal(classifyState({ loading: true }), 'loading')
  assert.equal(classifyState({ loading: false, errorKind: 'permission' }), 'permission')
  assert.equal(classifyState({ loading: false, errorKind: 'auth' }), 'auth')
  assert.equal(classifyState({ loading: false, errorKind: 'error' }), 'error')
  assert.equal(classifyState({ loading: false, errorKind: null, items: null }), 'loading')
  assert.equal(classifyState({ loading: false, errorKind: null, items: [] }), 'empty')
  assert.equal(classifyState({ loading: false, errorKind: null, items: [{ id: 1 }] }), 'ready')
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
