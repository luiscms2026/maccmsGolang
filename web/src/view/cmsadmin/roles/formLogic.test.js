import test from 'node:test'
import assert from 'node:assert/strict'

import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

test('emptyForm 返回可编辑字段', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.vod_id, '')
  assert.equal(f.sort, 0)
})

test('fromDetail 填充表单', () => {
  const f = fromDetail({
    id: 1,
    vod_id: 3,
    name: '角色名',
    actor_id: 0,
    sort: 2,
    status: 1,
    made_at: null
  })
  assert.equal(f.vod_id, 3)
  assert.equal(f.name, '角色名')
  assert.equal(f.sort, 2)
  assert.equal(f.made_at, '')
})

test('validateForm 新建要求 vod_id 与 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.vod_id = '3'
  f.name = '角色名'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 编辑时 vod_id 可省略', () => {
  const f = emptyForm()
  f.name = '角色名'
  assert.equal(validateForm(f, { isCreate: false }).ok, true)
})

test('validateForm 校验 jump_url 与越界整数', () => {
  const f = emptyForm()
  f.vod_id = '3'
  f.name = '角色名'
  f.jump_url = '//evil.com'
  assert.equal(validateForm(f, { isCreate: true }).ok, false)

  const g = emptyForm()
  g.vod_id = '3'
  g.name = '角色名'
  g.level = 10
  assert.equal(validateForm(g, { isCreate: true }).ok, false)
})

test('buildPayload 组装 payload', () => {
  const f = emptyForm()
  f.vod_id = '3'
  f.name = ' 角色名 '
  f.actor_id = '0'
  f.sort = 2
  const p = buildPayload(f)
  assert.equal(p.vod_id, 3)
  assert.equal(p.name, '角色名')
  assert.equal(p.sort, 2)
  assert.equal('made_at' in p, false)
})
