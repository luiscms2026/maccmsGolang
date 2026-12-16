import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  PAGE_MAX,
  PAGE_SIZES,
  TAG_KEYS,
  LIST_STATE,
  ERROR_KIND,
  normalizePageParams,
  buildQuery,
  totalPages,
  normalizeTag,
  parseListResponse,
  classifyError,
  deriveState
} from './listLogic.js'

// Synthetic only — no network, no store, no real data.

test('tag row contract is exactly id/name/slug/use_count', () => {
  assert.deepEqual(TAG_KEYS, ['id', 'name', 'slug', 'use_count'])
  assert.deepEqual([...PAGE_SIZES], [10, 20, 50, 100])
})

test('normalizePageParams applies v11 defaults', () => {
  for (const input of [undefined, null, {}, { page: '', per_page: '' }]) {
    const { page, perPage, errors } = normalizePageParams(input)
    assert.equal(page, DEFAULT_PAGE)
    assert.equal(perPage, DEFAULT_PER_PAGE)
    assert.deepEqual(errors, [])
  }
})

test('normalizePageParams passes valid boundaries through', () => {
  const { page, perPage, errors } = normalizePageParams({
    page: 5,
    per_page: 50
  })
  assert.equal(page, 5)
  assert.equal(perPage, 50)
  assert.deepEqual(errors, [])
})

test('normalizePageParams rejects page below 1, above max and non-integer', () => {
  assert.ok(normalizePageParams({ page: 0 }).errors.length)
  assert.ok(normalizePageParams({ page: -1 }).errors.length)
  assert.ok(normalizePageParams({ page: PAGE_MAX + 1 }).errors.length)
  assert.ok(normalizePageParams({ page: 'abc' }).errors.length)
  assert.ok(normalizePageParams({ page: 1.5 }).errors.length)
  // boundary itself is valid
  assert.deepEqual(normalizePageParams({ page: PAGE_MAX }).errors, [])
  assert.deepEqual(normalizePageParams({ page: 1 }).errors, [])
})

test('normalizePageParams rejects per_page outside 1..100 and non-integer', () => {
  assert.ok(normalizePageParams({ per_page: 0 }).errors.length)
  assert.ok(normalizePageParams({ per_page: 101 }).errors.length)
  assert.ok(normalizePageParams({ per_page: 'abc' }).errors.length)
  assert.deepEqual(normalizePageParams({ per_page: 1 }).errors, [])
  assert.deepEqual(normalizePageParams({ per_page: 100 }).errors, [])
})

test('buildQuery emits the wire query in snake_case', () => {
  const { query, errors } = buildQuery({ page: 3, per_page: 50 })
  assert.deepEqual(query, { page: 3, per_page: 50 })
  assert.deepEqual(errors, [])
  const bad = buildQuery({ page: 0 })
  assert.ok(bad.errors.length)
})

test('totalPages mirrors ceil(total/perPage) and guards perPage<=0', () => {
  assert.equal(totalPages(45, 20), 3)
  assert.equal(totalPages(20, 20), 1)
  assert.equal(totalPages(21, 20), 2)
  assert.equal(totalPages(0, 20), 0)
  assert.equal(totalPages(10, 0), 0)
})

test('normalizeTag coerces types and drops unknown keys', () => {
  assert.deepEqual(
    normalizeTag({ id: '1', name: 2, slug: 'x', use_count: '7', extra: true }),
    { id: 1, name: '2', slug: 'x', use_count: 7 }
  )
  assert.deepEqual(normalizeTag({}), { id: 0, name: '', slug: '', use_count: 0 })
})

test('parseListResponse handles the GVA code envelope', () => {
  const parsed = parseListResponse({
    code: 0,
    data: {
      items: [{ id: '2', name: '喜剧', slug: 'comedy', use_count: '7' }],
      pagination: { page: 1, per_page: 20, total: 45 }
    },
    msg: '成功'
  })
  assert.equal(parsed.ok, true)
  assert.deepEqual(parsed.items, [
    { id: 2, name: '喜剧', slug: 'comedy', use_count: 7 }
  ])
  assert.deepEqual(parsed.pagination, {
    page: 1,
    per_page: 20,
    total: 45,
    total_pages: 3
  })
})

test('parseListResponse handles the v11 status envelope wrapped in axios', () => {
  const wrapped = {
    data: {
      status: 'ok',
      data: {
        items: [{ id: 1, name: '动作', slug: 'action', use_count: 5 }],
        pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
      },
      trace_id: 't-1'
    },
    status: 200,
    headers: {},
    config: {}
  }
  const parsed = parseListResponse(wrapped)
  assert.equal(parsed.ok, true)
  assert.deepEqual(parsed.items, [
    { id: 1, name: '动作', slug: 'action', use_count: 5 }
  ])
  assert.deepEqual(parsed.pagination, {
    page: 1,
    per_page: 20,
    total: 1,
    total_pages: 1
  })
})

test('parseListResponse maps GVA error body to a failure result', () => {
  const parsed = parseListResponse({
    code: 7,
    data: { error: 'forbidden' },
    msg: '权限不足'
  })
  assert.equal(parsed.ok, false)
  assert.deepEqual(parsed.items, [])
  assert.equal(parsed.error.code, 'forbidden')
})

test('parseListResponse maps v11 error body to a failure result', () => {
  const parsed = parseListResponse({
    status: 'error',
    error: 'validation_failed',
    message: 'page 不能小于 1',
    trace_id: 't'
  })
  assert.equal(parsed.ok, false)
  assert.equal(parsed.error.code, 'validation_failed')
  assert.equal(parsed.error.message, 'page 不能小于 1')
})

test('parseListResponse flags an unrecognized body', () => {
  const parsed = parseListResponse({})
  assert.equal(parsed.ok, false)
  assert.equal(parsed.error.code, 'invalid_response')
})

test('classifyError maps 401/403/422/500 and network rejections', () => {
  const e403 = classifyError({
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
  })
  assert.equal(e403.kind, ERROR_KIND.FORBIDDEN)
  assert.equal(e403.code, 'forbidden')
  assert.equal(e403.message, '权限不足')

  const e401 = classifyError({ response: { status: 401, data: {} } })
  assert.equal(e401.kind, ERROR_KIND.UNAUTHENTICATED)

  const e422 = classifyError({
    response: {
      status: 422,
      data: { status: 'error', error: 'validation_failed', message: 'page 不能小于 1' }
    }
  })
  assert.equal(e422.kind, ERROR_KIND.VALIDATION)
  assert.equal(e422.code, 'validation_failed')

  const e500 = classifyError({ response: { status: 500, data: {} } })
  assert.equal(e500.kind, ERROR_KIND.SERVER)

  const eNet = classifyError({ message: 'Network Error' })
  assert.equal(eNet.kind, ERROR_KIND.NETWORK)
  assert.equal(eNet.code, 'network_error')
})

test('deriveState returns loading/empty/ready/error/forbidden', () => {
  assert.equal(deriveState(true, [], null), LIST_STATE.LOADING)
  assert.equal(deriveState(false, [], null), LIST_STATE.EMPTY)
  assert.equal(
    deriveState(false, [{ id: 1 }], null),
    LIST_STATE.READY
  )
  assert.equal(
    deriveState(false, [], { kind: ERROR_KIND.FORBIDDEN }),
    LIST_STATE.FORBIDDEN
  )
  assert.equal(
    deriveState(false, [], { kind: ERROR_KIND.SERVER }),
    LIST_STATE.ERROR
  )
})

test('end-to-end: query -> parse -> derive, success and permission denial', () => {
  // success path
  const { query, errors } = buildQuery({ page: 1, per_page: 20 })
  assert.deepEqual(errors, [])
  assert.deepEqual(query, { page: 1, per_page: 20 })

  const ok = parseListResponse({
    code: 0,
    data: {
      items: [{ id: 1, name: '动作', slug: 'action', use_count: 3 }],
      pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
    }
  })
  assert.equal(ok.ok, true)
  assert.equal(deriveState(false, ok.items, ok.error), LIST_STATE.READY)

  // empty page
  const empty = parseListResponse({
    code: 0,
    data: { items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }
  })
  assert.equal(deriveState(false, empty.items, empty.error), LIST_STATE.EMPTY)

  // permission denial
  const denied = classifyError({
    response: { status: 403, data: { status: 'error', error: 'forbidden', message: '权限不足' } }
  })
  assert.equal(deriveState(false, [], denied), LIST_STATE.FORBIDDEN)
})
