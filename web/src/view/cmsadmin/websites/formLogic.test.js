import test from 'node:test'
import assert from 'node:assert/strict'

import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

test('emptyForm 返回可编辑字段', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.type_id, '')
  assert.equal(f.status, 0)
})

test('fromDetail 填充表单', () => {
  const f = fromDetail({ id: 1, type_id: 3, name: '站点', level: 2, status: 1, tags: ['a'] })
  assert.equal(f.type_id, 3)
  assert.equal(f.name, '站点')
  assert.equal(f.level, 2)
  assert.deepEqual(f.tags, ['a'])
})

test('validateForm 新建要求 type_id 与 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.type_id = '3'
  f.name = '站点'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 校验 jump_url 与越界', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '站点'
  f.jump_url = '//evil.com'
  assert.equal(validateForm(f, { isCreate: true }).ok, false)

  const g = emptyForm()
  g.type_id = '3'
  g.name = '站点'
  g.level = 10
  assert.equal(validateForm(g, { isCreate: true }).ok, false)
})

test('buildPayload 组装 payload', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = ' 站点 '
  f.level = 2
  f.tags = [' a ', 'b']
  const p = buildPayload(f)
  assert.equal(p.type_id, 3)
  assert.equal(p.name, '站点')
  assert.equal(p.level, 2)
  assert.deepEqual(p.tags, ['a', 'b'])
})
