import test from 'node:test'
import assert from 'node:assert/strict'

import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

test('emptyForm 返回可编辑字段与一页正文', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.type_id, '')
  assert.equal(f.pages.length, 1)
  assert.deepEqual(f.tags, [])
})

test('fromDetail 填充表单（数字/字符串/数组）', () => {
  const f = fromDetail({
    id: 1,
    type_id: 3,
    name: '标题',
    author: '作者',
    level: 2,
    status: 1,
    tags: ['a', 'b'],
    pages: [{ title: 'T', note: 'N', content: 'C' }]
  })
  assert.equal(f.type_id, 3)
  assert.equal(f.name, '标题')
  assert.equal(f.level, 2)
  assert.deepEqual(f.tags, ['a', 'b'])
  assert.equal(f.pages[0].content, 'C')
})

test('validateForm 新建要求 type_id 与 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.type_id = '3'
  f.name = '标题'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 编辑时 type_id 可省略', () => {
  const f = emptyForm()
  f.name = '标题'
  assert.equal(validateForm(f, { isCreate: false }).ok, true)
})

test('validateForm 校验 jump_url 与越界整数', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '标题'
  f.jump_url = '//evil.com'
  assert.equal(validateForm(f, { isCreate: true }).ok, false)

  const g = emptyForm()
  g.type_id = '3'
  g.name = '标题'
  g.level = 10
  assert.equal(validateForm(g, { isCreate: true }).ok, false)
})

test('buildPayload 组装正文/标签/分类', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = ' 标题 '
  f.level = 2
  f.tags = [' a ', 'b']
  f.pages = [{ title: ' T ', note: ' N ', content: ' C ' }]
  const p = buildPayload(f)
  assert.equal(p.type_id, 3)
  assert.equal(p.name, '标题')
  assert.equal(p.level, 2)
  assert.deepEqual(p.tags, ['a', 'b'])
  assert.equal(p.pages[0].title, 'T')
  assert.equal(p.pages[0].content, ' C ')
})

test('relations 从 emptyForm/fromDetail/buildPayload 往返', () => {
  const f = emptyForm()
  assert.equal(f.relations, '')
  const g = fromDetail({ id: 1, relations: [{ dst_mid: 2, dst_id: 3 }] })
  assert.equal(g.relations, JSON.stringify([{ dst_mid: 2, dst_id: 3 }]))
  const p = buildPayload(g)
  assert.deepEqual(p.relations, [{ dst_mid: 2, dst_id: 3 }])
})
