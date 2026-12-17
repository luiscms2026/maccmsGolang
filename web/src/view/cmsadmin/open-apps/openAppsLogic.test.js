import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_DEFAULT,
  PAGE_MAX,
  PER_PAGE_DEFAULT,
  PER_PAGE_MAX,
  STATUS_DISABLED,
  STATUS_ENABLED,
  SECRET_MASK,
  SCOPE_CONTENT_READ,
  SCOPE_CONTENT_INGEST,
  VIEW_STATE,
  ERROR_KIND,
  toStatusNumber,
  buildOpenAppsQuery,
  unwrapData,
  normalizeScope,
  normalizeOpenAppItem,
  normalizeOpenApps,
  statusLabel,
  statusTagType,
  scopeLabel,
  classifyError,
  deriveViewState
} from './openAppsLogic.js'

// 合成数据：无真实凭据、无网络、无存储。

test('分页边界常量与 v11 Pagination 校验一致', () => {
  assert.equal(PAGE_DEFAULT, 1)
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(PER_PAGE_DEFAULT, 20)
  assert.equal(PER_PAGE_MAX, 100)
})

test('状态/掩码/scope 常量与 v11 契约一致', () => {
  assert.equal(STATUS_DISABLED, 0)
  assert.equal(STATUS_ENABLED, 1)
  assert.equal(SECRET_MASK, '********')
  assert.equal(SCOPE_CONTENT_READ, 'content:read')
  assert.equal(SCOPE_CONTENT_INGEST, 'content:ingest')
})

test('toStatusNumber：0/1 与 "0"/"1" 归一，其它一律 null（不过滤）', () => {
  assert.equal(toStatusNumber(0), 0)
  assert.equal(toStatusNumber(1), 1)
  assert.equal(toStatusNumber('0'), 0)
  assert.equal(toStatusNumber('1'), 1)
  assert.equal(toStatusNumber(null), null)
  assert.equal(toStatusNumber(undefined), null)
  assert.equal(toStatusNumber(''), null)
  assert.equal(toStatusNumber(2), null)
  assert.equal(toStatusNumber('01'), null)
  assert.equal(toStatusNumber('abc'), null)
})

test('buildOpenAppsQuery：缺省回退 page=1/per_page=20 且不带 status', () => {
  assert.deepEqual(buildOpenAppsQuery(), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(undefined, undefined, undefined), { page: 1, per_page: 20 })
})

test('buildOpenAppsQuery：合法值原样转成查询串契约', () => {
  assert.deepEqual(buildOpenAppsQuery(3, 50), { page: 3, per_page: 50 })
  assert.deepEqual(buildOpenAppsQuery('3', '50'), { page: 3, per_page: 50 })
  // status 过滤：0/1（数字或数字字符串）都携带
  assert.deepEqual(buildOpenAppsQuery(1, 20, 1), { page: 1, per_page: 20, status: 1 })
  assert.deepEqual(buildOpenAppsQuery(1, 20, 0), { page: 1, per_page: 20, status: 0 })
  assert.deepEqual(buildOpenAppsQuery(1, 20, '1'), { page: 1, per_page: 20, status: 1 })
})

test('buildOpenAppsQuery：越界/非法值回退默认（服务端 422 兜底）', () => {
  assert.deepEqual(buildOpenAppsQuery(0, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(-1, 20), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(1, 0), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(1, 200), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(1, 'abc'), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(PAGE_MAX + 1, 20), { page: 1, per_page: 20 })
})

test('buildOpenAppsQuery：status 非法值省略（不伪造过滤）', () => {
  assert.deepEqual(buildOpenAppsQuery(1, 20, 2), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(1, 20, 'abc'), { page: 1, per_page: 20 })
  assert.deepEqual(buildOpenAppsQuery(1, 20, null), { page: 1, per_page: 20 })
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

test('normalizeScope：只保留字符串成员，非法形状回退空数组', () => {
  assert.deepEqual(normalizeScope(['content:read', 'content:ingest']), ['content:read', 'content:ingest'])
  assert.deepEqual(normalizeScope(['content:read', 1, null, 'x']), ['content:read', 'x'])
  assert.deepEqual(normalizeScope(undefined), [])
  assert.deepEqual(normalizeScope('content:read'), [])
})

test('normalizeOpenAppItem：字段白名单与类型对齐 v11 format()', () => {
  const raw = {
    id: 7,
    name: '采集服务',
    app_key: '0123456789abcdef0123456789abcdef',
    app_secret: '********',
    status: 1,
    scope: ['content:read', 'content:ingest'],
    daily_quota: 10000,
    remark: '内部调用',
    last_called_at: '2026-01-01 00:00:00',
    created_at: '2026-01-01 00:00:00',
    updated_at: '2026-01-01 00:00:00',
    // 只读/越权字段应被丢弃
    password: 'x',
    real_secret: 'plaintext'
  }
  assert.deepEqual(normalizeOpenAppItem(raw), {
    id: 7,
    name: '采集服务',
    app_key: '0123456789abcdef0123456789abcdef',
    app_secret: '********',
    status: 1,
    scope: ['content:read', 'content:ingest'],
    daily_quota: 10000,
    remark: '内部调用',
    last_called_at: '2026-01-01 00:00:00',
    created_at: '2026-01-01 00:00:00',
    updated_at: '2026-01-01 00:00:00'
  })
})

test('normalizeOpenAppItem：缺省字段不抛错、类型兜底、last_called_at 保 null', () => {
  assert.deepEqual(normalizeOpenAppItem(undefined), {
    id: 0,
    name: '',
    app_key: '',
    app_secret: '',
    status: 0,
    scope: [],
    daily_quota: 0,
    remark: '',
    last_called_at: null,
    created_at: '',
    updated_at: ''
  })
  const odd = normalizeOpenAppItem({ status: 'x', daily_quota: 'abc', scope: null, last_called_at: null })
  assert.equal(odd.status, 0)
  assert.equal(odd.daily_quota, 0)
  assert.deepEqual(odd.scope, [])
  assert.equal(odd.last_called_at, null)
})

test('normalizeOpenApps：items + pagination 归一且 total_pages 缺失时按 total 推算', () => {
  const data = {
    items: [
      { id: 2, name: 'b', status: 0 },
      { id: 1, name: 'a', status: 1 }
    ],
    pagination: { page: 2, per_page: 20, total: 45, total_pages: 3 }
  }
  const out = normalizeOpenApps(data)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].id, 2)
  assert.equal(out.page, 2)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 45)
  assert.equal(out.totalPages, 3)
})

test('normalizeOpenApps：空/畸形响应归一为空页', () => {
  const out = normalizeOpenApps(undefined)
  assert.deepEqual(out.items, [])
  assert.equal(out.page, 1)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 0)
  assert.equal(out.totalPages, 0)

  const noPagination = normalizeOpenApps({ items: [], pagination: { total: 45 } })
  assert.equal(noPagination.total, 45)
  assert.equal(noPagination.totalPages, 3) // ceil(45/20)
})

test('statusLabel / statusTagType：0/1 映射，越界给中性值', () => {
  assert.equal(statusLabel(1), '启用')
  assert.equal(statusLabel(0), '禁用')
  assert.equal(statusTagType(1), 'success')
  assert.equal(statusTagType(0), 'info')
  assert.equal(statusLabel(9), '未知')
  assert.equal(statusTagType(9), 'info')
})

test('scopeLabel：已知 scope 映射显示名，未知值原样返回', () => {
  assert.equal(scopeLabel('content:read'), '内容读取')
  assert.equal(scopeLabel('content:ingest'), '内容接收')
  assert.equal(scopeLabel('unknown:scope'), 'unknown:scope')
})

test('classifyError：403 → forbidden（权限反例）', () => {
  const err = {
    response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } }
  }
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
