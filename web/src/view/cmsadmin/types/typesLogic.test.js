import test from 'node:test'
import assert from 'node:assert/strict'

import {
  ALLOWED_MID,
  MID_LABELS,
  ERROR_KIND,
  midOptions,
  normalizeMid,
  normalizeNode,
  normalizeTreeEnvelope,
  classifyHttpError,
  sumCc,
  countNodes,
  statusLabel,
  statusType,
  initialLoadState,
  reduceLoadState,
  viewState
} from './typesLogic.js'

// Synthetic only — no network, no store, no real credentials.
const rawNode = (overrides = {}) => ({
  id: 1,
  name: '电影',
  en: 'movie',
  sort: 0,
  mid: 1,
  pid: 0,
  status: 1,
  tpl: '',
  tpl_list: '',
  tpl_detail: '',
  tpl_play: '',
  tpl_down: '',
  seo_key: '',
  seo_des: '',
  seo_title: '',
  union_ids: [],
  extend: {},
  logo: '',
  pic: '',
  jump_url: '',
  cc: 0,
  ...overrides
})

test('ALLOWED_MID matches v11 mac_get_mid_code set (7 values)', () => {
  assert.deepEqual([...ALLOWED_MID], [1, 2, 3, 8, 9, 11, 12])
})

test('MID_LABELS covers every allowed mid', () => {
  for (const m of ALLOWED_MID) {
    assert.equal(typeof MID_LABELS[m], 'string')
    assert.ok(MID_LABELS[m].length > 0)
  }
  assert.equal(MID_LABELS[1], '影片')
  assert.equal(MID_LABELS[12], '漫画')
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

test('normalizeMid accepts number and numeric-string mids', () => {
  assert.deepEqual(normalizeMid(2), { value: 2, valid: true })
  assert.deepEqual(normalizeMid('12'), { value: 12, valid: true })
  assert.deepEqual(normalizeMid('8'), { value: 8, valid: true })
})

test('normalizeMid rejects out-of-range, fractional and non-numeric mids', () => {
  for (const raw of ['99', '0', '-1', 'abc', '1.5', '1,2']) {
    const { valid } = normalizeMid(raw)
    assert.equal(valid, false, `expected invalid: ${raw}`)
  }
  assert.equal(normalizeMid(3.5).valid, false)
})

test('normalizeNode coerces server fields to the render shape', () => {
  const node = normalizeNode(
    rawNode({
      id: '7',
      name: '动作片',
      cc: '12',
      status: '0',
      sort: '-3'
    })
  )
  assert.equal(node.id, 7)
  assert.equal(node.name, '动作片')
  assert.equal(node.cc, 12)
  assert.equal(node.status, 0)
  assert.equal(node.sort, -3)
})

test('normalizeNode defaults missing children to [] and clamps cc to >= 0', () => {
  const node = normalizeNode(rawNode({ cc: -5 }))
  assert.deepEqual(node.children, [])
  assert.equal(node.cc, 0)
})

test('normalizeNode maps children recursively and preserves extend object', () => {
  const node = normalizeNode(
    rawNode({
      extend: { banner: 'x' },
      children: [rawNode({ id: 2, pid: 1, cc: 3 })]
    })
  )
  assert.equal(node.children.length, 1)
  assert.equal(node.children[0].id, 2)
  assert.equal(node.children[0].cc, 3)
  assert.deepEqual(node.extend, { banner: 'x' })
})

test('normalizeTreeEnvelope parses a GVA success envelope', () => {
  const res = normalizeTreeEnvelope({
    code: 0,
    data: { items: [rawNode({ id: 1, cc: 5 }), rawNode({ id: 2 })] },
    msg: '成功'
  })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 2)
  assert.equal(res.items[0].cc, 5)
})

test('normalizeTreeEnvelope treats missing items as a server failure', () => {
  const res = normalizeTreeEnvelope({ code: 0, data: {}, msg: '成功' })
  assert.equal(res.ok, false)
  assert.equal(res.error.kind, ERROR_KIND.SERVER)
})

test('normalizeTreeEnvelope maps error machine codes', () => {
  assert.equal(
    normalizeTreeEnvelope({ code: 7, data: { error: 'forbidden' }, msg: '权限不足' })
      .error.kind,
    ERROR_KIND.FORBIDDEN
  )
  assert.equal(
    normalizeTreeEnvelope({ code: 7, data: { error: 'unauthorized' }, msg: '' })
      .error.kind,
    ERROR_KIND.UNAUTHENTICATED
  )
  assert.equal(
    normalizeTreeEnvelope({ code: 7, data: { error: 'validation_failed' }, msg: '' })
      .error.kind,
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

test('sumCc totals top-level content counts without double counting children', () => {
  // Parent cc already rolls up its child's direct cc (v11 tree semantics).
  const items = [
    { cc: 5, children: [{ cc: 3 }] },
    { cc: 2, children: [{ cc: 2 }] }
  ]
  assert.equal(sumCc(items), 7)
})

test('countNodes counts every node in the tree', () => {
  const items = [
    { children: [{}, {}] },
    { children: [] }
  ]
  assert.equal(countNodes(items), 4)
})

test('statusLabel/statusType mirror v11 status semantics', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '禁用')
  assert.equal(statusType(1), 'success')
  assert.equal(statusType(0), 'info')
})

test('reduceLoadState drives loading -> success -> tree', () => {
  let s = initialLoadState()
  s = reduceLoadState(s, { type: 'start' })
  assert.equal(s.loading, true)
  assert.equal(viewState(s), 'loading')

  s = reduceLoadState(s, { type: 'success', items: [rawNode()] })
  assert.equal(s.loading, false)
  assert.equal(s.loaded, true)
  assert.equal(s.error, null)
  assert.equal(viewState(s), 'tree')
})

test('reduceLoadState surfaces empty state on zero items', () => {
  const s = reduceLoadState(initialLoadState(), { type: 'success', items: [] })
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
    reduceLoadState(initialLoadState(), { type: 'success', items: [rawNode()] }),
    { type: 'failure', error: { kind: ERROR_KIND.NETWORK, code: '', message: '网络错误' } }
  )
  assert.equal(viewState(s), 'error')
  assert.deepEqual(s.items, [])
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
