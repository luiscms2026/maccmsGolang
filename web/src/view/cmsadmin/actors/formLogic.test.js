import test from 'node:test'
import assert from 'node:assert/strict'

import {
  emptyForm,
  fromDetail,
  validateForm,
  buildPayload,
  FIELD_LIMITS
} from './formLogic.js'

test('emptyForm 返回全部可编辑字段', () => {
  const f = emptyForm()
  assert.equal(f.name, '')
  assert.equal(f.type_id, '')
  assert.equal(f.level, 0)
  assert.equal(f.status, 0)
})

test('fromDetail 填充表单（字符串与整数、made_at null → ""）', () => {
  const f = fromDetail({
    id: 1,
    type_id: 3,
    name: '张三',
    en: 'zhangsan',
    level: 3,
    status: 1,
    made_at: null,
    sex: '女'
  })
  assert.equal(f.type_id, 3)
  assert.equal(f.name, '张三')
  assert.equal(f.level, 3)
  assert.equal(f.status, 1)
  assert.equal(f.made_at, '')
  assert.equal(f.sex, '女')
})

test('validateForm 新建要求 type_id 与 name', () => {
  assert.equal(validateForm(emptyForm(), { isCreate: true }).ok, false)
  const f = emptyForm()
  f.type_id = '3'
  f.name = '张三'
  assert.equal(validateForm(f, { isCreate: true }).ok, true)
})

test('validateForm 编辑时 type_id 可省略（保留原值）', () => {
  const f = emptyForm()
  f.name = '张三'
  assert.equal(validateForm(f, { isCreate: false }).ok, true)
})

test('validateForm 校验超长字段与越界整数', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '张三'
  f.sex = '男女'
  assert.equal(validateForm(f, { isCreate: true }).ok, false)

  const g = emptyForm()
  g.type_id = '3'
  g.name = '张三'
  g.level = 10
  assert.equal(validateForm(g, { isCreate: true }).ok, false)
})

test('validateForm 校验 jump_url 与 content 字节上限', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '张三'
  f.jump_url = '//evil.com'
  assert.equal(validateForm(f, { isCreate: true }).ok, false)

  const g = emptyForm()
  g.type_id = '3'
  g.name = '张三'
  g.content = 'x'.repeat(FIELD_LIMITS.content.maxBytes + 1)
  assert.equal(validateForm(g, { isCreate: true }).ok, false)
})

test('buildPayload 提交标量字段并 trim，made_at 为空则省略', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = ' 张三 '
  f.level = 2
  f.status = 1
  const p = buildPayload(f, { isCreate: true })
  assert.equal(p.type_id, 3)
  assert.equal(p.name, '张三')
  assert.equal(p.level, 2)
  assert.equal(p.status, 1)
  assert.equal('made_at' in p, false)
})

test('buildPayload made_at 非空时转存储格式', () => {
  const f = emptyForm()
  f.type_id = '3'
  f.name = '张三'
  f.made_at = '2026-01-02T03:04:05'
  const p = buildPayload(f, { isCreate: true })
  assert.equal(p.made_at, '2026-01-02 03:04:05')
})
