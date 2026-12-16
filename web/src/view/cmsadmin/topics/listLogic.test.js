import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DEFAULT_PAGE,
  DEFAULT_PER_PAGE,
  MAX_PER_PAGE,
  MAX_WD_LENGTH,
  TOPIC_STATUS,
  hasDisallowedChar,
  buildQuery,
  normalizePage,
  classifyError,
  statusLabel,
  statusTagType
} from './listLogic.js'

// 合成数据，无真实凭据、无网络、无存储。

test('buildQuery 缺省值：page=1 / per_page=20 / recycle=0，不发送 status/wd', () => {
  const { params, errors } = buildQuery({})
  assert.equal(errors.length, 0)
  assert.deepEqual(params, {
    page: DEFAULT_PAGE,
    per_page: DEFAULT_PER_PAGE,
    recycle: 0
  })
})

test('buildQuery 透传合法 page/per_page/status/wd/recycle', () => {
  const { params, errors } = buildQuery({
    page: 3,
    perPage: 50,
    status: 1,
    wd: ' 动作  ',
    recycle: true
  })
  assert.equal(errors.length, 0)
  assert.deepEqual(params, {
    page: 3,
    per_page: 50,
    recycle: 1,
    status: 1,
    wd: '动作'
  })
})

test('buildQuery 接受数字串且不发送空 wd（去空白后为空）', () => {
  const { params, errors } = buildQuery({
    page: '2',
    perPage: '30',
    status: '0',
    wd: '   ',
    recycle: '0'
  })
  assert.equal(errors.length, 0)
  assert.deepEqual(params, {
    page: 2,
    per_page: 30,
    recycle: 0,
    status: 0
  })
  assert.ok(!('wd' in params))
})

test('buildQuery 反例：page<1 / per_page 越界 / status 越界 / recycle 非法', () => {
  const { errors } = buildQuery({
    page: 0,
    perPage: MAX_PER_PAGE + 1,
    status: 2,
    recycle: 'yes'
  })
  assert.deepEqual(
    errors.map((e) => e.field),
    ['page', 'per_page', 'recycle', 'status']
  )
})

test('buildQuery 反例：带前导零的数字串、小数、负数均拒绝', () => {
  assert.equal(buildQuery({ page: '01' }).errors.length, 1)
  assert.equal(buildQuery({ page: 1.5 }).errors.length, 1)
  assert.equal(buildQuery({ perPage: -1 }).errors.length, 1)
})

test('buildQuery 反例：wd 超长 / 含控制字符', () => {
  assert.equal(buildQuery({ wd: 'a'.repeat(MAX_WD_LENGTH + 1) }).errors.length, 1)
  assert.equal(buildQuery({ wd: 'a\u0000b' }).errors.length, 1)
  assert.equal(buildQuery({ wd: 'a\u202Ab' }).errors.length, 1)
})

test('hasDisallowedChar 镜像 FormatCharGuard：放行 ZWNJ/ZWJ/SHY，拦截其余格式字符', () => {
  assert.equal(hasDisallowedChar('a\nb'), true)
  assert.equal(hasDisallowedChar('a\u200Cb'), false) // ZWNJ 放行
  assert.equal(hasDisallowedChar('a\u200Db'), false) // ZWJ 放行
  assert.equal(hasDisallowedChar('a\u00ADb'), false) // SHY 放行
  assert.equal(hasDisallowedChar('a\u200Bb'), true) // ZWSP 拦截
  assert.equal(hasDisallowedChar('a\uFEFFb'), true) // BOM/ZWNBSP 拦截
  assert.equal(hasDisallowedChar('正常文本'), false)
})

test('normalizePage 归一化合法 GVA 信封并透传 items/pagination', () => {
  const items = [
    { id: 1, name: '专题A', en: 'topic-a', status: 1, sort: 0, level: 0, pic: '', hits: 10, hits_day: 1, hits_week: 2, hits_month: 3, updated_at: '2026-01-01 00:00:00', recycled_at: null }
  ]
  const pagination = { page: 1, per_page: 20, total: 1, total_pages: 1 }
  const result = normalizePage({ code: 0, data: { items, pagination }, msg: '成功' })
  assert.equal(result.ok, true)
  assert.deepEqual(result.items, items)
  assert.deepEqual(result.pagination, pagination)
})

test('normalizePage 反例：非 0 code / 缺 data / items 非数组 / 缺 pagination', () => {
  assert.equal(normalizePage(null).ok, false)
  assert.equal(normalizePage({ code: 7, msg: '失败' }).ok, false)
  assert.equal(normalizePage({ code: 0 }).ok, false)
  assert.equal(normalizePage({ code: 0, data: { items: 'x', pagination: {} } }).ok, false)
  assert.equal(normalizePage({ code: 0, data: { items: [] } }).ok, false)
})

test('classifyError 按 HTTP 状态分类：401/403/422/500/无响应', () => {
  const err = (status, msg) => ({
    response: status ? { status, data: { msg } } : undefined
  })
  assert.equal(classifyError(err(401, '请先登录')).kind, 'unauthenticated')
  assert.equal(classifyError(err(403, '权限不足')).kind, 'forbidden')
  assert.equal(classifyError(err(422, '参数校验失败')).kind, 'validation')
  assert.equal(classifyError(err(500, '内部错误')).kind, 'server')
  assert.equal(classifyError(err(503, '')).kind, 'server')
  assert.equal(classifyError({}).kind, 'network')
})

test('classifyError 回退文案：无 msg 时按状态给出默认提示', () => {
  const err = (status) => ({ response: { status, data: {} } })
  assert.equal(classifyError(err(403)).message, '无 topic.read 权限')
  assert.equal(classifyError(err(422)).message, '请求参数不合法')
})

test('statusLabel / statusTagType 映射专题状态语义（0=隐藏 1=显示）', () => {
  assert.equal(statusLabel(TOPIC_STATUS.HIDDEN), '隐藏')
  assert.equal(statusLabel(TOPIC_STATUS.VISIBLE), '显示')
  assert.equal(statusTagType(TOPIC_STATUS.HIDDEN), 'info')
  assert.equal(statusTagType(TOPIC_STATUS.VISIBLE), 'success')
})
