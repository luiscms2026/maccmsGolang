import test from 'node:test'
import assert from 'node:assert/strict'

import {
  NAME_MAX,
  MAX_IDS,
  MAX_TAG_ID,
  runeCount,
  validateName,
  validateDeleteIds,
  parseMutationResponse,
  classifyMutationError
} from './formLogic.js'

test('constants match the v11 write contract', () => {
  assert.equal(NAME_MAX, 500)
  assert.equal(MAX_IDS, 1000)
  assert.equal(MAX_TAG_ID, 4294967295)
})

test('runeCount counts code points', () => {
  assert.equal(runeCount('影视'), 2)
  assert.equal(runeCount(''), 0)
  assert.equal(runeCount(42), 0)
})

test('validateName accepts a non-empty name within bounds', () => {
  const { ok, name } = validateName(' 科幻 ')
  assert.equal(ok, true)
  assert.equal(name, ' 科幻 ')
})

test('validateName rejects empty and over-long names', () => {
  assert.equal(validateName('').ok, false)
  assert.equal(validateName('   ').ok, false)
  assert.equal(validateName('x'.repeat(NAME_MAX + 1)).ok, false)
  assert.equal(validateName('x'.repeat(NAME_MAX)).ok, true)
  assert.equal(validateName(123).ok, false)
})

test('validateDeleteIds validates the ids list', () => {
  assert.equal(validateDeleteIds([1, 2, 3]).ok, true)
  assert.deepEqual(validateDeleteIds([1, 2, 3]).ids, [1, 2, 3])
  assert.equal(validateDeleteIds([]).ok, false)
  assert.equal(validateDeleteIds([0]).ok, false)
  assert.equal(validateDeleteIds([MAX_TAG_ID + 1]).ok, false)
  assert.equal(validateDeleteIds([1.5]).ok, false)
  assert.equal(validateDeleteIds(Array.from({ length: MAX_IDS + 1 }, (_, i) => i + 1)).ok, false)
})

test('parseMutationResponse parses GVA and v11 success envelopes', () => {
  const gva = parseMutationResponse({ code: 0, data: { id: 9 }, msg: '成功' })
  assert.equal(gva.ok, true)
  assert.equal(gva.data.id, 9)

  const v11 = parseMutationResponse({ status: 'ok', data: {}, trace_id: 't1' })
  assert.equal(v11.ok, true)
})

test('parseMutationResponse extracts machine codes from failures', () => {
  const dup = parseMutationResponse({ code: 7, data: { error: 'tag_name_duplicate' }, msg: '标签名已存在' })
  assert.equal(dup.ok, false)
  assert.equal(dup.error.code, 'tag_name_duplicate')

  const inUse = parseMutationResponse({ status: 'error', error: 'tag_in_use', message: '标签仍被引用' })
  assert.equal(inUse.ok, false)
  assert.equal(inUse.error.code, 'tag_in_use')
})

test('classifyMutationError maps duplicate/in-use/forbidden/network', () => {
  const dup = classifyMutationError({
    response: { status: 422, data: { code: 7, data: { error: 'tag_name_duplicate' }, msg: 'x' } }
  })
  assert.equal(dup.code, 'tag_name_duplicate')

  const inUse = classifyMutationError({
    response: { status: 422, data: { error: 'tag_in_use' } }
  })
  assert.equal(inUse.code, 'tag_in_use')

  const forbidden = classifyMutationError({
    response: { status: 403, data: { code: 7, data: {}, msg: '权限不足' } }
  })
  assert.equal(forbidden.code, 'forbidden')

  const network = classifyMutationError({ message: 'ECONNREFUSED' })
  assert.equal(network.code, 'network_error')
})
