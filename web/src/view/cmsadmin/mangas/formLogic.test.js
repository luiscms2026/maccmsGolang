import test from 'node:test'
import assert from 'node:assert/strict'

import { emptyForm, fromDetail, validateForm, buildPayload } from './formLogic.js'

test('emptyForm 返回可编辑字段与一条空线路', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.type_id, '')
  assert.equal(f.chapter_sources.length, 1)
  assert.equal(f.chapter_sources[0].chapters.length, 1)
})

test('fromDetail 填充表单', () => {
  const f = fromDetail({
    id: 1,
    type_id: 3,
    name: '漫画',
    author: '作者',
    level: 2,
    status: 1,
    tags: ['a'],
    chapter_sources: [{ sid: 1, name: 'src', chapters: [{ nid: 1, name: '第1话', url: 'http://x', pages: ['p1', 'p2'] }] }]
  })
  assert.equal(f.type_id, 3)
  assert.equal(f.name, '漫画')
  assert.deepEqual(f.tags, ['a'])
  assert.equal(f.chapter_sources[0].sid, 1)
  assert.equal(f.chapter_sources[0].chapters[0].pages, 'p1\np2')
})

test('validateForm 新建要求 type_id 与 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.type_id = '3'
  f.name = '漫画'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 校验越界', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '漫画'
  f.level = 10
  assert.equal(validateForm(f, { isCreate: true }).ok, false)
})

test('buildPayload 组装正文/标签/章节', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = ' 漫画 '
  f.level = 2
  f.tags = [' a ', 'b']
  f.chapter_sources = [{ sid: '1', name: 'src', chapters: [{ nid: '1', name: '第1话', url: 'http://x', pages: 'p1\np2\n' }] }]
  const p = buildPayload(f)
  assert.equal(p.type_id, 3)
  assert.equal(p.name, '漫画')
  assert.deepEqual(p.tags, ['a', 'b'])
  assert.equal(p.chapter_sources[0].sid, 1)
  assert.equal(p.chapter_sources[0].chapters[0].nid, 1)
  assert.deepEqual(p.chapter_sources[0].chapters[0].pages, ['p1', 'p2'])
})
