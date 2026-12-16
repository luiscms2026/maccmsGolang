import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_DEFAULT,
  PAGE_MAX,
  PER_PAGE_DEFAULT,
  PER_PAGE_MAX,
  VIEW_STATE,
  ERROR_KIND,
  buildPlayersQuery,
  unwrapData,
  normalizePlayerItem,
  normalizePlayers,
  classifyError,
  deriveViewState
} from './playersLogic.js'

// 合成数据：无真实凭据、无网络、无存储。

test('分页边界常量与 v11 Pagination 校验一致', () => {
  assert.equal(PAGE_DEFAULT, 1)
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(PER_PAGE_DEFAULT, 20)
  assert.equal(PER_PAGE_MAX, 100)
})

test('buildPlayersQuery：缺省回退 page=1/per_page=20', () => {
  assert.deepEqual(buildPlayersQuery(), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery(undefined, undefined), { page: 1, per_page: 20 })
})

test('buildPlayersQuery：合法值原样转成查询串契约', () => {
  assert.deepEqual(buildPlayersQuery(3, 50), { page: 3, per_page: 50 })
  // 数字字符串（分页组件可能产出）也归一成整数
  assert.deepEqual(buildPlayersQuery('3', '50'), { page: 3, per_page: 50 })
  assert.deepEqual(buildPlayersQuery(1, 100), { page: 1, per_page: 100 })
})

test('buildPlayersQuery：越界/非法值回退到默认（服务端 422 兜底）', () => {
  assert.deepEqual(buildPlayersQuery(0, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery(-1, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery(1, 0), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery(1, 200), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery(1, 'abc'), { page: 1, per_page: 20 })
  assert.deepEqual(buildPlayersQuery('abc', 20), { page: 1, per_page: 20 })
  // page 上限
  assert.deepEqual(buildPlayersQuery(PAGE_MAX + 1, 20), { page: 1, per_page: 20 })
})

test('unwrapData：GVA 信封 / v11 信封 / 已解包三种形状', () => {
  const gva = { code: 0, data: { items: [], pagination: {} }, msg: '成功' }
  assert.deepEqual(unwrapData(gva), { items: [], pagination: {} })

  const v11 = { status: 'ok', data: { items: [], pagination: {} }, trace_id: 't' }
  assert.deepEqual(unwrapData(v11), { items: [], pagination: {} })

  const bare = { items: [], pagination: {} }
  assert.deepEqual(unwrapData(bare), { items: [], pagination: {} })

  assert.deepEqual(unwrapData(null), {})
  assert.deepEqual(unwrapData(undefined), {})
})

test('normalizePlayerItem：字段白名单与类型对齐 v11 format()', () => {
  const raw = {
    code: 'dplayer',
    name: 'DPlayer',
    show_name: 'DPlayer 播放器',
    status: 1,
    sort: 0,
    target: 1,
    parse_url: 'https://play.example.test/dp/',
    is_parse: 1,
    tip: '通用解析',
    options: { description: '描述', js: 'function(){...}', i18n: { en: { tip: 'tip-en' } } },
    // 只读/越权字段应被丢弃
    id: 999,
    created_at: '2026-01-01 00:00:00',
    password: 'x'
  }
  assert.deepEqual(normalizePlayerItem(raw), {
    code: 'dplayer',
    name: 'DPlayer',
    show_name: 'DPlayer 播放器',
    status: 1,
    sort: 0,
    target: 1,
    parse_url: 'https://play.example.test/dp/',
    is_parse: 1,
    tip: '通用解析',
    options: { description: '描述', js: 'function(){...}', i18n: { en: { tip: 'tip-en' } } }
  })
})

test('normalizePlayerItem：缺省字段不抛错、类型兜底', () => {
  assert.deepEqual(normalizePlayerItem(undefined), {
    code: '',
    name: '',
    show_name: '',
    status: 0,
    sort: 0,
    target: 0,
    parse_url: '',
    is_parse: 0,
    tip: '',
    options: { description: '', js: '', i18n: {} }
  })
  // 数字字段以字符串/非法形式传入时回退 0
  const odd = normalizePlayerItem({ status: 'x', sort: 'not-an-int', options: null })
  assert.equal(odd.status, 0)
  assert.equal(odd.sort, 0)
  assert.deepEqual(odd.options, { description: '', js: '', i18n: {} })
})

test('normalizePlayers：items + pagination 归一且 total_pages 缺失时按 total 推算', () => {
  const data = {
    items: [{ code: 'a', status: 1 }, { code: 'b', status: 0 }],
    pagination: { page: 2, per_page: 20, total: 45, total_pages: 3 }
  }
  const out = normalizePlayers(data)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].code, 'a')
  assert.equal(out.page, 2)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 45)
  assert.equal(out.totalPages, 3)
})

test('normalizePlayers：空/畸形响应归一为空页', () => {
  const out = normalizePlayers(undefined)
  assert.deepEqual(out.items, [])
  assert.equal(out.page, 1)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 0)
  assert.equal(out.totalPages, 0)

  const noPagination = normalizePlayers({ items: [], pagination: { total: 45 } })
  assert.equal(noPagination.total, 45)
  assert.equal(noPagination.totalPages, 3) // ceil(45/20)
})

test('classifyError：403 → forbidden（权限反例）', () => {
  const err = { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }
  assert.deepEqual(classifyError(err), { kind: ERROR_KIND.FORBIDDEN, code: 'forbidden', message: '权限不足' })
})

test('classifyError：401 → unauthorized；v11 信封错误体也取码', () => {
  const err401 = { response: { status: 401, data: { status: 'error', error: 'unauthorized', message: '未登录' } } }
  assert.equal(classifyError(err401).kind, ERROR_KIND.UNAUTHORIZED)
  assert.equal(classifyError(err401).code, 'unauthorized')
})

test('classifyError：422 → validation_failed；5xx → server；无响应 → network', () => {
  assert.equal(
    classifyError({ response: { status: 422, data: { code: 7, data: { error: 'validation_failed' } } } }).kind,
    ERROR_KIND.VALIDATION
  )
  assert.equal(
    classifyError({ response: { status: 500, data: { code: 7, data: { error: 'internal_error' } } } }).kind,
    ERROR_KIND.SERVER
  )
  assert.equal(classifyError({ message: 'Network Error' }).kind, ERROR_KIND.NETWORK)
  assert.equal(classifyError({ response: { status: 0, data: {} } }).kind, ERROR_KIND.NETWORK)
})

test('classifyError：缺机器码时按 HTTP 状态给默认码', () => {
  assert.equal(classifyError({ response: { status: 403, data: {} } }).code, 'forbidden')
  assert.equal(classifyError({ response: { status: 500, data: {} } }).code, 'internal_error')
})

test('deriveViewState：加载中优先', () => {
  assert.equal(deriveViewState({ loading: true, ok: true, kind: '', items: [] }), VIEW_STATE.LOADING)
})

test('deriveViewState：403/401 → 权限态；其它失败 → 错误态', () => {
  assert.equal(
    deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.FORBIDDEN, items: [] }),
    VIEW_STATE.PERMISSION
  )
  assert.equal(
    deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.UNAUTHORIZED, items: [] }),
    VIEW_STATE.PERMISSION
  )
  assert.equal(
    deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.SERVER, items: [] }),
    VIEW_STATE.ERROR
  )
})

test('deriveViewState：成功空/非空 → EMPTY / READY', () => {
  assert.equal(deriveViewState({ loading: false, ok: true, kind: '', items: [] }), VIEW_STATE.EMPTY)
  assert.equal(
    deriveViewState({ loading: false, ok: true, kind: '', items: [{ code: 'a' }] }),
    VIEW_STATE.READY
  )
})
