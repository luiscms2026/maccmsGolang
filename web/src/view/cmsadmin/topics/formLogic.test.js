import test from 'node:test'
import assert from 'node:assert/strict'

import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

test('emptyForm 返回可编辑字段', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.status, 1)
  assert.deepEqual(f.tags, [])
})

test('fromDetail 填充表单', () => {
  const f = fromDetail({ id: 1, name: '专题', en: 'topic', level: 2, status: 1, tags: ['a'] })
  assert.equal(f.name, '专题')
  assert.equal(f.level, 2)
  assert.deepEqual(f.tags, ['a'])
})

test('validateForm 要求 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.name = '专题'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 校验越界整数', () => {
  const f = emptyForm()
  f.name = '专题'
  f.level = 10
  assert.equal(validateForm(f, { isCreate: true }).ok, false)
})

test('buildPayload 组装 payload', () => {
  const f = emptyForm()
  f.name = ' 专题 '
  f.level = 2
  f.tags = [' a ', 'b']
  const p = buildPayload(f)
  assert.equal(p.name, '专题')
  assert.equal(p.level, 2)
  assert.deepEqual(p.tags, ['a', 'b'])
})
