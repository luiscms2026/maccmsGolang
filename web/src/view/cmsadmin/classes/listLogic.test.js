import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  PAGE_MAX,
  PAGE_SIZES,
  CLASS_KEYS,
  ALLOWED_MID,
  MID_LABELS,
  ERROR_KIND,
  midOptions,
  midLabel,
  normalizeMid,
  buildQuery,
  normalizeClass,
  normalizePagination,
  normalizePageEnvelope,
  classifyHttpError,
  initialLoadState,
  reduceLoadState,
  viewState
} from './listLogic.js'

// Synthetic only — no network, no store, no real credentials.

const rawClass = (overrides = {}) => ({
  id: 1,
  name: '动作',
  mid: 1,
  use_count: 0,
  ...overrides
})

test('class row contract is exactly id/name/mid/use_count', () => {
  assert.deepEqual(CLASS_KEYS, ['id', 'name', 'mid', 'use_count'])
  assert.deepEqual([...PAGE_SIZES], [10, 20, 50, 100])
})

test('ALLOWED_MID matches v11 KlassService::ALLOWED_MID (8 values incl. 0)', () => {
  assert.deepEqual([...ALLOWED_MID], [0, 1, 2, 3, 8, 9, 11, 12])
})

test('MID_LABELS covers every allowed mid and midLabel falls back to the number', () => {
  for (const m of ALLOWED_MID) {
    assert.equal(typeof MID_LABELS[m], 'string')
    assert.ok(MID_LABELS[m].length > 0)
  }
  assert.equal(MID_LABELS[0], '通用')
  assert.equal(MID_LABELS[1], '影片')
  assert.equal(MID_LABELS[12], '漫画')
  assert.equal(midLabel(99), '99')
  assert.equal(midLabel(null), '')
})

test('midOptions returns exactly one option per allowed mid', () => {
  const opts = midOptions()
  assert.equal(opts.length, ALLOWED_MID.length)
  assert.deepEqual(
    opts.map((o) => o.value),
    [...ALLOWED_MID]
  )
})

test('normalizeMid maps empty/absent filter to null (all)', () => {
  for (const raw of [null, undefined, '']) {
    const { value, valid } = normalizeMid(raw)
    assert.equal(value, null)
    assert.equal(valid, true)
  }
})

test('normalizeMid accepts 0 (通用) and numeric/numeric-string mids', () => {
  assert.deepEqual(normalizeMid(0), { value: 0, valid: true })
  assert.deepEqual(normalizeMid(2), { value: 2, valid: true })
  assert.deepEqual(normalizeMid('12'), { value: 12, valid: true })
  assert.deepEqual(normalizeMid('8'), { value: 8, valid: true })
})

test('normalizeMid rejects out-of-range, fractional and non-numeric mids', () => {
  for (const raw of ['99', '-1', 'abc', '1.5', '1,2', '4', '5', '6', '7', '10', '13']) {
    const { valid } = normalizeMid(raw)
    assert.equal(valid, false, `expected invalid: ${raw}`)
  }
  assert.equal(normalizeMid(3.5).valid, false)
  assert.equal(normalizeMid(-1).valid, false)
})

test('buildQuery applies v11 defaults and emits snake_case params', () => {
  const { params, errors } = buildQuery({})
  assert.deepEqual(params, { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE })
  assert.deepEqual(errors, [])
})

test('buildQuery passes valid boundaries and an optional mid through', () => {
  const { params, errors } = buildQuery({ page: 5, perPage: 50, mid: 1 })
  assert.deepEqual(params, { page: 5, per_page: 50, mid: 1 })
  assert.deepEqual(errors, [])
})

test('buildQuery omits mid when null/empty and includes 0 (通用) when set', () => {
  assert.deepEqual(buildQuery({ mid: null }).params, { page: 1, per_page: 20 })
  assert.deepEqual(buildQuery({ mid: '' }).params, { page: 1, per_page: 20 })
  assert.equal(buildQuery({ mid: 0 }).params.mid, 0)
})

test('buildQuery rejects page below 1, above max and non-integer', () => {
  for (const page of [0, -1, PAGE_MAX + 1, 'abc', 1.5]) {
    assert.ok(buildQuery({ page }).errors.length, `expected page invalid: ${page}`)
  }
  assert.deepEqual(buildQuery({ page: PAGE_MAX }).errors, [])
  assert.deepEqual(buildQuery({ page: 1 }).errors, [])
})

test('buildQuery rejects per_page outside 1..100 and non-integer', () => {
  for (const perPage of [0, 101, 'abc', 1.5]) {
    assert.ok(buildQuery({ perPage }).errors.length, `expected per_page invalid: ${perPage}`)
  }
  assert.deepEqual(buildQuery({ perPage: 1 }).errors, [])
  assert.deepEqual(buildQuery({ perPage: 100 }).errors, [])
})

test('buildQuery rejects mid outside the allowed set', () => {
  for (const mid of [4, 99, 'abc', '1.5']) {
    const { errors } = buildQuery({ mid })
    assert.ok(errors.length, `expected mid invalid: ${mid}`)
    assert.equal(errors[0].field, 'mid')
  }
})

test('normalizeClass coerces types and drops unknown keys', () => {
  assert.deepEqual(
    normalizeClass({ id: '1', name: 2, mid: '3', use_count: '7', extra: true }),
    { id: 1, name: '2', mid: 3, use_count: 7 }
  )
  assert.deepEqual(normalizeClass({}), { id: 0, name: '', mid: 0, use_count: 0 })
})

test('normalizePagination mirrors ceil(total/perPage) and derives total_pages', () => {
  assert.deepEqual(
    normalizePagination({ page: 1, per_page: 20, total: 45 }),
    { page: 1, per_page: 20, total: 45, total_pages: 3 }
  )
  assert.deepEqual(
    normalizePagination({ page: 2, per_page: 20, total: 20 }),
    { page: 2, per_page: 20, total: 20, total_pages: 1 }
  )
  // per_page <= 0 guard -> total_pages 0
  assert.deepEqual(
    normalizePagination({ page: 1, per_page: 0, total: 10 }),
    { page: 1, per_page: 0, total: 10, total_pages: 0 }
  )
})

test('normalizePageEnvelope parses a GVA success envelope', () => {
  const res = normalizePageEnvelope({
    code: 0,
    data: {
      items: [rawClass({ id: '2', name: '喜剧', mid: 1, use_count: '7' })],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
    },
    msg: '成功'
  })
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [{ id: 2, name: '喜剧', mid: 1, use_count: 7 }])
  assert.deepEqual(res.pagination, {
    page: 1,
    per_page: 20,
    total: 1,
    total_pages: 1
  })
})

test('normalizePageEnvelope normalizes empty items and derives total_pages', () => {
  const res = normalizePageEnvelope({
    code: 0,
    data: { items: [], pagination: { page: 1, per_page: 20, total: 45 } }
  })
  assert.equal(res.ok, true)
  assert.deepEqual(res.items, [])
  assert.equal(res.pagination.total_pages, 3)
})

test('normalizePageEnvelope treats missing items/pagination as a server failure', () => {
  assert.equal(normalizePageEnvelope({ code: 0, data: {} }).ok, false)
  assert.equal(
    normalizePageEnvelope({ code: 0, data: { items: [], pagination: {} } }).ok,
    true
  )
  assert.equal(
    normalizePageEnvelope({ code: 0, data: { items: [], pagination: null } }).ok,
    false
  )
})

test('normalizePageEnvelope maps error machine codes to kinds', () => {
  assert.equal(
    normalizePageEnvelope({ code: 7, data: { error: 'forbidden' }, msg: '权限不足' }).error.kind,
    ERROR_KIND.FORBIDDEN
  )
  assert.equal(
    normalizePageEnvelope({ code: 7, data: { error: 'unauthorized' }, msg: '' }).error.kind,
    ERROR_KIND.UNAUTHENTICATED
  )
  assert.equal(
    normalizePageEnvelope({ code: 7, data: { error: 'validation_failed' }, msg: '' }).error.kind,
    ERROR_KIND.VALIDATION
  )
})

test('classifyHttpError maps a network failure (no response)', () => {
  const res = classifyHttpError(new Error('boom'))
  assert.equal(res.ok, false)
  assert.equal(res.error.kind, ERROR_KIND.NETWORK)
})

test('classifyHttpError maps HTTP statuses to error kinds', () => {
  const http = (status, error) => ({
    response: { status, data: { code: 7, data: { error }, msg: 'm' } }
  })
  assert.equal(classifyHttpError(http(401, 'unauthorized')).error.kind, ERROR_KIND.UNAUTHENTICATED)
  assert.equal(classifyHttpError(http(403, 'forbidden')).error.kind, ERROR_KIND.FORBIDDEN)
  assert.equal(classifyHttpError(http(422, 'validation_failed')).error.kind, ERROR_KIND.VALIDATION)
  assert.equal(classifyHttpError(http(404, 'not_found')).error.kind, ERROR_KIND.NOT_FOUND)
  assert.equal(classifyHttpError(http(500, 'internal_error')).error.kind, ERROR_KIND.SERVER)
})

test('reduceLoadState drives loading -> success -> ready', () => {
  let s = initialLoadState()
  assert.equal(s.loading, false)
  assert.equal(s.loaded, false)
  s = reduceLoadState(s, { type: 'start' })
  assert.equal(s.loading, true)
  assert.equal(viewState(s), 'loading')

  s = reduceLoadState(s, {
    type: 'success',
    items: [rawClass()],
    pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
  })
  assert.equal(s.loading, false)
  assert.equal(s.loaded, true)
  assert.equal(s.error, null)
  assert.equal(viewState(s), 'ready')
  assert.equal(s.pagination.total, 1)
})

test('reduceLoadState surfaces empty state on zero items', () => {
  const s = reduceLoadState(initialLoadState(), {
    type: 'success',
    items: [],
    pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 }
  })
  assert.equal(viewState(s), 'empty')
})

test('reduceLoadState surfaces permission (403) and auth (401) states', () => {
  const forbidden = reduceLoadState(initialLoadState(), {
    type: 'failure',
    error: { kind: ERROR_KIND.FORBIDDEN, code: 'forbidden', message: '无权限' }
  })
  assert.equal(viewState(forbidden), 'forbidden')

  const auth = reduceLoadState(initialLoadState(), {
    type: 'failure',
    error: { kind: ERROR_KIND.UNAUTHENTICATED, code: 'unauthorized', message: '未登录' }
  })
  assert.equal(viewState(auth), 'unauthenticated')
})

test('reduceLoadState surfaces generic error and clears items', () => {
  const s = reduceLoadState(
    reduceLoadState(initialLoadState(), {
      type: 'success',
      items: [rawClass()],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
    }),
    { type: 'failure', error: { kind: ERROR_KIND.NETWORK, code: '', message: '网络错误' } }
  )
  assert.equal(viewState(s), 'error')
  assert.deepEqual(s.items, [])
  assert.equal(s.pagination.total, 0)
})

test('reduceLoadState start clears a previous error for a retry', () => {
  let s = reduceLoadState(initialLoadState(), {
    type: 'failure',
    error: { kind: ERROR_KIND.FORBIDDEN, code: 'forbidden', message: '' }
  })
  s = reduceLoadState(s, { type: 'start' })
  assert.equal(s.loading, true)
  assert.equal(s.error, null)
})

test('end-to-end: query -> normalize -> viewState, success and permission denial', () => {
  // success path (mid=1 filtered page)
  const { params, errors } = buildQuery({ page: 1, perPage: 20, mid: 1 })
  assert.deepEqual(errors, [])
  assert.deepEqual(params, { page: 1, per_page: 20, mid: 1 })

  const ok = normalizePageEnvelope({
    code: 0,
    data: {
      items: [rawClass({ id: 1, name: '动作', mid: 1, use_count: 3 })],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
    }
  })
  assert.equal(ok.ok, true)
  const ready = reduceLoadState(initialLoadState(), {
    type: 'success',
    items: ok.items,
    pagination: ok.pagination
  })
  assert.equal(viewState(ready), 'ready')

  // permission denial
  const denied = classifyHttpError({
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
  })
  const forbidden = reduceLoadState(initialLoadState(), {
    type: 'failure',
    error: denied.error
  })
  assert.equal(viewState(forbidden), 'forbidden')
})
