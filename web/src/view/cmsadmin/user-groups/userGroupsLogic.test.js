import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_DEFAULT,
  PAGE_MAX,
  PER_PAGE_DEFAULT,
  PER_PAGE_MAX,
  VIEW_STATE,
  ERROR_KIND,
  buildUserGroupsQuery,
  unwrapData,
  normalizeTypeRules,
  normalizeUserGroupItem,
  normalizeUserGroups,
  classifyError,
  deriveViewState,
  formatTypeRules,
  formatPointsPricing
} from './userGroupsLogic.js'

// 合成数据：无真实凭据、无网络、无存储。

test('分页边界常量与 v11 Pagination 校验一致', () => {
  assert.equal(PAGE_DEFAULT, 1)
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(PER_PAGE_DEFAULT, 20)
  assert.equal(PER_PAGE_MAX, 100)
})

test('buildUserGroupsQuery：缺省回退 page=1/per_page=20', () => {
  assert.deepEqual(buildUserGroupsQuery(), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery(undefined, undefined), { page: 1, per_page: 20 })
})

test('buildUserGroupsQuery：合法值原样转成查询串契约', () => {
  assert.deepEqual(buildUserGroupsQuery(3, 50), { page: 3, per_page: 50 })
  // 数字字符串（分页组件可能产出）也归一成整数
  assert.deepEqual(buildUserGroupsQuery('3', '50'), { page: 3, per_page: 50 })
  assert.deepEqual(buildUserGroupsQuery(1, 100), { page: 1, per_page: 100 })
})

test('buildUserGroupsQuery：越界/非法值回退到默认（服务端 422 兜底）', () => {
  assert.deepEqual(buildUserGroupsQuery(0, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery(-1, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery(1, 0), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery(1, 200), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery(1, 'abc'), { page: 1, per_page: 20 })
  assert.deepEqual(buildUserGroupsQuery('abc', 20), { page: 1, per_page: 20 })
  // page 上限
  assert.deepEqual(buildUserGroupsQuery(PAGE_MAX + 1, 20), { page: 1, per_page: 20 })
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

test('normalizeTypeRules：通配 * 原样保留，整数仅保留 1..65535', () => {
  assert.deepEqual(normalizeTypeRules(['*']), ['*'])
  assert.deepEqual(normalizeTypeRules([1, 2, 3]), [1, 2, 3])
  assert.deepEqual(normalizeTypeRules(['1', '2']), [1, 2])
  assert.deepEqual(normalizeTypeRules([1, '*', 2]), [1, '*', 2])
  // 越界/非法元素丢弃，不转成 0
  assert.deepEqual(normalizeTypeRules([0, -1, 65536, 'abc', 3]), [3])
  assert.deepEqual(normalizeTypeRules('not-an-array'), [])
  assert.deepEqual(normalizeTypeRules(undefined), [])
})

test('normalizeUserGroupItem：字段白名单与类型对齐 v11 format()', () => {
  const raw = {
    id: 3,
    name: 'VIP',
    status: 1,
    type_rules: ['*'],
    popedom: { '1': { '1': true, '2': true, '3': false, '4': false, '5': false } },
    points_exempt: true,
    points_day: 100,
    points_week: 200,
    points_month: 300,
    points_year: 400,
    points_free: 0,
    activity_points: { day: 80 },
    activity_start_at: { day: null },
    activity_end_at: { day: '2026-12-31 23:59:59' },
    created_at: '2026-09-13T12:00:00+08:00',
    updated_at: '2026-09-13T12:00:00+08:00',
    // 只读/越权字段应被丢弃
    secret: 'x',
    password: 'y'
  }
  assert.deepEqual(normalizeUserGroupItem(raw), {
    id: 3,
    name: 'VIP',
    status: 1,
    type_rules: ['*'],
    popedom: { '1': { '1': true, '2': true, '3': false, '4': false, '5': false } },
    points_exempt: true,
    points_day: 100,
    points_week: 200,
    points_month: 300,
    points_year: 400,
    points_free: 0,
    activity_points: { day: 80 },
    activity_start_at: { day: null },
    activity_end_at: { day: '2026-12-31 23:59:59' },
    created_at: '2026-09-13T12:00:00+08:00',
    updated_at: '2026-09-13T12:00:00+08:00'
  })
})

test('normalizeUserGroupItem：缺省字段不抛错、类型兜底', () => {
  const out = normalizeUserGroupItem(undefined)
  assert.equal(out.id, 0)
  assert.equal(out.name, '')
  assert.equal(out.status, 0)
  assert.deepEqual(out.type_rules, [])
  assert.deepEqual(out.popedom, {})
  assert.equal(out.points_exempt, false)
  assert.equal(out.points_day, 0)
  assert.equal(out.points_week, 0)
  assert.equal(out.points_month, 0)
  assert.equal(out.points_year, 0)
  assert.equal(out.points_free, 0)
  assert.deepEqual(out.activity_points, {})
  assert.deepEqual(out.activity_start_at, {})
  assert.deepEqual(out.activity_end_at, {})
  assert.equal(out.created_at, '')
  assert.equal(out.updated_at, '')

  // 数字字段以字符串/非法形式传入时回退 0
  const odd = normalizeUserGroupItem({ status: 'x', points_day: 'not-an-int', points_exempt: 'false' })
  assert.equal(odd.status, 0)
  assert.equal(odd.points_day, 0)
  assert.equal(odd.points_exempt, false)
})

test('normalizeUserGroups：items + pagination 归一且 total_pages 缺失时按 total 推算', () => {
  const data = {
    items: [{ id: 1, name: '游客', status: 1 }, { id: 2, name: '默认会员', status: 1 }],
    pagination: { page: 2, per_page: 20, total: 45, total_pages: 3 }
  }
  const out = normalizeUserGroups(data)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].id, 1)
  assert.equal(out.items[0].name, '游客')
  assert.equal(out.page, 2)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 45)
  assert.equal(out.totalPages, 3)
})

test('normalizeUserGroups：空/畸形响应归一为空页', () => {
  const out = normalizeUserGroups(undefined)
  assert.deepEqual(out.items, [])
  assert.equal(out.page, 1)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 0)
  assert.equal(out.totalPages, 0)

  const noPagination = normalizeUserGroups({ items: [], pagination: { total: 45 } })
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
    deriveViewState({ loading: false, ok: true, kind: '', items: [{ id: 1 }] }),
    VIEW_STATE.READY
  )
})

test('formatTypeRules：通配/空/整数数组的可读文本', () => {
  assert.equal(formatTypeRules(['*']), '全部')
  assert.equal(formatTypeRules([1, '*']), '全部')
  assert.equal(formatTypeRules([1, 2, 3]), '1, 2, 3')
  assert.equal(formatTypeRules([]), '无')
  assert.equal(formatTypeRules(undefined), '无')
})

test('formatPointsPricing：四档定价摘要', () => {
  assert.equal(
    formatPointsPricing({ points_day: 100, points_week: 200, points_month: 300, points_year: 400 }),
    '日100 周200 月300 年400'
  )
  assert.equal(formatPointsPricing(undefined), '日0 周0 月0 年0')
})
