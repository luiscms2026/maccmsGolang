import test from 'node:test'
import assert from 'node:assert/strict'

import {
  PAGE_DEFAULT,
  PAGE_MAX,
  PER_PAGE_DEFAULT,
  PER_PAGE_MAX,
  NAME_MAX,
  WD_MAX,
  ID_MAX,
  BATCH_MAX,
  MIN_TARGET_GROUP_ID,
  COUPON_TYPE,
  COUPON_SCENE,
  COUPON_STATUS,
  COUPON_VALIDITY,
  VIP_LONG_WHITELIST,
  VIEW_STATE,
  ERROR_KIND,
  codePointLength,
  buildCouponsQuery,
  unwrapData,
  normalizeCouponItem,
  normalizeCoupons,
  classifyError,
  deriveViewState,
  statusLabel,
  statusTagType,
  typeLabel,
  sceneLabel,
  targetSummary,
  targetToText,
  isValidDecimal,
  decimalGreaterThanZero,
  decimalInOpenUnit,
  isValidDatetime,
  parseTargetText,
  validateCouponField,
  buildCouponPayload,
  buildDeleteManyPayload
} from './couponsLogic.js'

// 合成数据：无真实凭据、无网络、无存储。

test('边界常量与 v11 契约一致', () => {
  assert.equal(PAGE_DEFAULT, 1)
  assert.equal(PAGE_MAX, 1000000000)
  assert.equal(PER_PAGE_DEFAULT, 20)
  assert.equal(PER_PAGE_MAX, 100)
  assert.equal(NAME_MAX, 100)
  assert.equal(WD_MAX, 100)
  assert.equal(ID_MAX, 4294967295)
  assert.equal(BATCH_MAX, 1000)
  assert.equal(MIN_TARGET_GROUP_ID, 3)
  assert.deepEqual(VIP_LONG_WHITELIST, ['day', 'week', 'month', 'year'])
})

test('codePointLength 用码点计数（代理对算一个）', () => {
  assert.equal(codePointLength('ab'), 2)
  assert.equal(codePointLength('券名'), 2)
  assert.equal(codePointLength('😀a'), 2) // emoji 是代理对，算 1 个码点
  assert.equal(codePointLength(''), 0)
  assert.equal(codePointLength(undefined), 0)
})

// ---- buildCouponsQuery ----

test('buildCouponsQuery：缺省回退 page=1/per_page=20 且不携带筛选键', () => {
  assert.deepEqual(buildCouponsQuery(), { page: 1, per_page: 20 })
  assert.deepEqual(buildCouponsQuery({}), { page: 1, per_page: 20 })
})

test('buildCouponsQuery：合法筛选与分页原样携带', () => {
  assert.deepEqual(
    buildCouponsQuery({
      page: 3,
      perPage: 50,
      status: COUPON_STATUS.ENABLED,
      scene: COUPON_SCENE.VIP,
      type: COUPON_TYPE.DISCOUNT,
      validity: COUPON_VALIDITY.ACTIVE,
      wd: ' 满减 '
    }),
    {
      page: 3,
      per_page: 50,
      status: 1,
      scene: 'vip',
      type: 'discount',
      validity: 'active',
      wd: '满减'
    }
  )
})

test('buildCouponsQuery：status=0（停用）也携带，不因 falsy 丢弃', () => {
  assert.deepEqual(buildCouponsQuery({ status: COUPON_STATUS.DISABLED }), {
    page: 1,
    per_page: 20,
    status: 0
  })
})

test('buildCouponsQuery：非法筛选值丢弃（服务端 422 兜底）', () => {
  assert.deepEqual(buildCouponsQuery({ status: 2, scene: 'x', type: 'y', validity: 'z' }), {
    page: 1,
    per_page: 20
  })
})

test('buildCouponsQuery：分页越界回退默认', () => {
  assert.deepEqual(buildCouponsQuery({ page: 0, perPage: 0 }), { page: 1, per_page: 20 })
  assert.deepEqual(buildCouponsQuery({ page: -1, perPage: 200 }), { page: 1, per_page: 20 })
  assert.deepEqual(buildCouponsQuery({ page: 'abc', perPage: 'x' }), { page: 1, per_page: 20 })
})

// ---- unwrapData ----

test('unwrapData：GVA / v11 / 已解包三种形状', () => {
  assert.deepEqual(unwrapData({ code: 0, data: { items: [], pagination: {} }, msg: 'ok' }), {
    items: [],
    pagination: {}
  })
  assert.deepEqual(unwrapData({ status: 'ok', data: { a: 1 }, trace_id: 't' }), { a: 1 })
  assert.deepEqual(unwrapData({ items: [], pagination: {} }), { items: [], pagination: {} })
  assert.deepEqual(unwrapData(null), {})
  assert.deepEqual(unwrapData(undefined), {})
})

// ---- normalizeCouponItem ----

test('normalizeCouponItem：字段白名单与类型对齐 couponDTO', () => {
  const raw = {
    id: 7,
    name: '满50减10',
    type: 'amount',
    value: '10.00',
    min_price: '50.00',
    scene: 'all',
    target: { groups: [3, 4], longs: ['month'] },
    total: 100,
    received: 5,
    used: 1,
    per_user: 1,
    start_at: '2026-12-01 00:00:00',
    end_at: '2026-12-31 23:59:59',
    status: 1,
    created_at: '2026-11-01 00:00:00',
    // 只读/越权字段应被丢弃
    password: 'x',
    extra: 'y'
  }
  assert.deepEqual(normalizeCouponItem(raw), {
    id: 7,
    name: '满50减10',
    type: 'amount',
    value: '10.00',
    min_price: '50.00',
    scene: 'all',
    target: { groups: [3, 4], longs: ['month'] },
    total: 100,
    received: 5,
    used: 1,
    per_user: 1,
    start_at: '2026-12-01 00:00:00',
    end_at: '2026-12-31 23:59:59',
    status: 1,
    created_at: '2026-11-01 00:00:00'
  })
})

test('normalizeCouponItem：target 非对象/空回退 null；缺省字段不抛错', () => {
  assert.equal(normalizeCouponItem({ target: 'str' }).target, null)
  assert.equal(normalizeCouponItem({ target: null }).target, null)
  assert.equal(normalizeCouponItem(undefined).target, null)
  const odd = normalizeCouponItem({ status: 'x', total: 'nope', per_user: 'x' })
  assert.equal(odd.status, 0)
  assert.equal(odd.total, 0)
  assert.equal(odd.per_user, 1) // 非法回退 1
  // 合法整数 0 保留（只读透传，不做钳制）
  assert.equal(normalizeCouponItem({ per_user: 0 }).per_user, 0)
})

// ---- normalizeCoupons ----

test('normalizeCoupons：items + pagination 归一且 total_pages 缺失时按 total 推算', () => {
  const data = {
    items: [{ id: 2, name: 'a' }, { id: 1, name: 'b' }],
    pagination: { page: 2, per_page: 20, total: 45, total_pages: 3 }
  }
  const out = normalizeCoupons(data)
  assert.equal(out.items.length, 2)
  assert.equal(out.items[0].id, 2)
  assert.equal(out.page, 2)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 45)
  assert.equal(out.totalPages, 3)
})

test('normalizeCoupons：空/畸形响应归一为空页', () => {
  const out = normalizeCoupons(undefined)
  assert.deepEqual(out.items, [])
  assert.equal(out.page, 1)
  assert.equal(out.perPage, 20)
  assert.equal(out.total, 0)
  assert.equal(out.totalPages, 0)
})

// ---- classifyError ----

test('classifyError：403 → forbidden；401 → unauthorized；404 → not_found', () => {
  const err403 = { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } }
  assert.deepEqual(classifyError(err403), {
    kind: ERROR_KIND.FORBIDDEN,
    code: 'forbidden',
    message: '权限不足',
    httpStatus: 403
  })
  assert.equal(classifyError({ response: { status: 401, data: { status: 'error', error: 'unauthorized' } } }).kind, ERROR_KIND.UNAUTHORIZED)
  assert.equal(classifyError({ response: { status: 404, data: { code: 7, data: { error: 'not_found' } } } }).kind, ERROR_KIND.NOT_FOUND)
})

test('classifyError：422 → validation；5xx → server；无响应 → network', () => {
  assert.equal(
    classifyError({ response: { status: 422, data: { code: 7, data: { error: 'coupon_in_use' }, msg: '被引用' } } }).kind,
    ERROR_KIND.VALIDATION
  )
  assert.equal(
    classifyError({ response: { status: 422, data: { code: 7, data: { error: 'coupon_in_use' } } } }).code,
    'coupon_in_use'
  )
  assert.equal(classifyError({ response: { status: 500, data: { code: 7, data: { error: 'internal_error' } } } }).kind, ERROR_KIND.SERVER)
  assert.equal(classifyError({ message: 'Network Error' }).kind, ERROR_KIND.NETWORK)
  assert.equal(classifyError({ response: { status: 0, data: {} } }).kind, ERROR_KIND.NETWORK)
})

test('classifyError：缺机器码时按 HTTP 状态给默认码', () => {
  assert.equal(classifyError({ response: { status: 403, data: {} } }).code, 'forbidden')
  assert.equal(classifyError({ response: { status: 404, data: {} } }).code, 'not_found')
  assert.equal(classifyError({ response: { status: 500, data: {} } }).code, 'internal_error')
})

// ---- deriveViewState ----

test('deriveViewState：加载中优先；403/401 → 权限态；其它失败 → 错误态', () => {
  assert.equal(deriveViewState({ loading: true, ok: true, kind: '', items: [] }), VIEW_STATE.LOADING)
  assert.equal(deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.FORBIDDEN, items: [] }), VIEW_STATE.PERMISSION)
  assert.equal(deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.UNAUTHORIZED, items: [] }), VIEW_STATE.PERMISSION)
  assert.equal(deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.NOT_FOUND, items: [] }), VIEW_STATE.ERROR)
  assert.equal(deriveViewState({ loading: false, ok: false, kind: ERROR_KIND.SERVER, items: [] }), VIEW_STATE.ERROR)
})

test('deriveViewState：成功空/非空 → EMPTY / READY', () => {
  assert.equal(deriveViewState({ loading: false, ok: true, kind: '', items: [] }), VIEW_STATE.EMPTY)
  assert.equal(deriveViewState({ loading: false, ok: true, kind: '', items: [{ id: 1 }] }), VIEW_STATE.READY)
})

// ---- 展示辅助 ----

test('statusLabel/statusTagType/typeLabel/sceneLabel', () => {
  assert.equal(statusLabel(COUPON_STATUS.ENABLED), '启用')
  assert.equal(statusLabel(COUPON_STATUS.DISABLED), '停用')
  assert.equal(statusTagType(1), 'success')
  assert.equal(statusTagType(0), 'info')
  assert.equal(typeLabel('amount'), '满减')
  assert.equal(typeLabel('discount'), '折扣')
  assert.equal(typeLabel(''), '—')
  assert.equal(sceneLabel('all'), '全场')
  assert.equal(sceneLabel('recharge'), '充值')
  assert.equal(sceneLabel('vip'), '会员')
})

test('targetSummary/targetToText', () => {
  assert.equal(targetSummary(null), '不限')
  assert.equal(targetSummary({ groups: [3] }), '{"groups":[3]}')
  assert.equal(targetToText(null), '')
  assert.equal(targetToText({ groups: [3] }), '{"groups":[3]}')
})

// ---- 小数与时间校验 ----

test('isValidDecimal：接受合法非负小数、拒绝非法', () => {
  for (const ok of ['0', '0.5', '0.50', '100', '100.00', '+10', '0.01']) {
    assert.equal(isValidDecimal(ok), true, `${ok} 应合法`)
  }
  for (const bad of ['', '-1', '1e2', '10.', '.5', 'abc', '1.2.3']) {
    assert.equal(isValidDecimal(bad), false, `${bad} 应非法`)
  }
})

test('decimalGreaterThanZero / decimalInOpenUnit', () => {
  assert.equal(decimalGreaterThanZero('0.01'), true)
  assert.equal(decimalGreaterThanZero('10'), true)
  assert.equal(decimalGreaterThanZero('0'), false)
  assert.equal(decimalGreaterThanZero('0.00'), false)
  assert.equal(decimalGreaterThanZero('-1'), false)
  assert.equal(decimalInOpenUnit('0.9'), true)
  assert.equal(decimalInOpenUnit('0.01'), true)
  assert.equal(decimalInOpenUnit('1'), false)
  assert.equal(decimalInOpenUnit('0'), false)
  assert.equal(decimalInOpenUnit('0.00'), false)
  assert.equal(decimalInOpenUnit('1.5'), false)
})

test('decimalGreaterThanZero / decimalInOpenUnit：int64 溢出拒绝（P1 修复）', () => {
  // 服务端 parseDecimal 对整数部分 strconv.ParseInt(…,64)，超 int64 上限 → 422。
  assert.equal(decimalGreaterThanZero('99999999999999999999'), false) // 20 位超界
  assert.equal(decimalGreaterThanZero('9223372036854775808'), false) // 2^63 超界
  assert.equal(decimalGreaterThanZero('9223372036854775807'), true) // int64 上界恰好合法
  assert.equal(decimalInOpenUnit('99999999999999999999'), false)
})

test('isValidDatetime：空串不设限；合法日期通过', () => {
  assert.equal(isValidDatetime(''), true)
  assert.equal(isValidDatetime('2026-12-01 00:00:00'), true)
  assert.equal(isValidDatetime('2026-02-28 23:59:59'), true)
  assert.equal(isValidDatetime('2028-02-29 23:59:59'), true) // 闰年 2 月 29
  assert.equal(isValidDatetime('not-a-date'), false)
  assert.equal(isValidDatetime('2026-12-01'), false)
})

test('isValidDatetime：拒绝不存在的时刻与越界字段（P1 修复）', () => {
  // new Date() 会宽容归一，但服务端 time.Parse 拒绝这些：
  assert.equal(isValidDatetime('2026-02-30 00:00:00'), false) // 2 月无 30 日
  assert.equal(isValidDatetime('2026-02-29 00:00:00'), false) // 非闰年
  assert.equal(isValidDatetime('2026-13-01 00:00:00'), false) // 月越界
  assert.equal(isValidDatetime('2026-12-01 24:00:00'), false) // 时越界
  assert.equal(isValidDatetime('2026-12-01 23:60:00'), false) // 分越界
  assert.equal(isValidDatetime('2026-12-01 23:59:60'), false) // 秒越界（闰秒）
  assert.equal(isValidDatetime('2026-00-01 00:00:00'), false) // 月 0
  assert.equal(isValidDatetime('2026-12-00 00:00:00'), false) // 日 0
  assert.equal(isValidDatetime('2026-12-32 00:00:00'), false) // 日 32
})

// ---- parseTargetText ----

test('parseTargetText：空串 → null 不限', () => {
  assert.deepEqual(parseTargetText('all', ''), { ok: true, value: null })
  assert.deepEqual(parseTargetText('vip', '  '), { ok: true, value: null })
})

test('parseTargetText：非法 JSON 拒绝', () => {
  const res = parseTargetText('all', '{bad json')
  assert.equal(res.ok, false)
})

test('parseTargetText：scene=all 接受 null/数组/对象，拒绝标量（P1 修复）', () => {
  assert.deepEqual(parseTargetText('all', '[1,2]'), { ok: true, value: [1, 2] })
  assert.deepEqual(parseTargetText('all', '{"x":1}'), { ok: true, value: { x: 1 } })
  assert.deepEqual(parseTargetText('all', 'null'), { ok: true, value: null })
  // 服务端 targetField 只接受 null/数组/对象，标量 422：
  assert.equal(parseTargetText('all', '123').ok, false)
  assert.equal(parseTargetText('all', '"abc"').ok, false)
  assert.equal(parseTargetText('all', 'true').ok, false)
  assert.equal(parseTargetText('all', '3.14').ok, false)
})

test('parseTargetText：scene=recharge 仅接受数组', () => {
  assert.deepEqual(parseTargetText('recharge', '["alipay"]'), { ok: true, value: ['alipay'] })
  assert.equal(parseTargetText('recharge', '{"a":1}').ok, false)
  assert.equal(parseTargetText('recharge', '1').ok, false)
})

test('parseTargetText：scene=vip 形状校验（groups ≥3、longs 白名单、非法键）', () => {
  assert.deepEqual(
    parseTargetText('vip', '{"groups":[3,4],"longs":["month"]}'),
    { ok: true, value: { groups: [3, 4], longs: ['month'] } }
  )
  // groups 含 <3 拒绝
  assert.equal(parseTargetText('vip', '{"groups":[2]}').ok, false)
  // groups 非整数拒绝
  assert.equal(parseTargetText('vip', '{"groups":["3"]}').ok, false)
  // longs 含白名单外拒绝
  assert.equal(parseTargetText('vip', '{"longs":["forever"]}').ok, false)
  // 非法键拒绝
  assert.equal(parseTargetText('vip', '{"other":1}').ok, false)
  // 数组拒绝
  assert.equal(parseTargetText('vip', '[1]').ok, false)
})

test('parseTargetText：scene=vip groups 拒绝裸整数之外的 JSON 数字（P1 修复）', () => {
  // 服务端 jsonIntAtLeast 只认纯数字字面量，JSON.parse 会把 3.0/3e2 归一成 3，
  // 客户端必须看原始 token 拒绝：
  assert.equal(parseTargetText('vip', '{"groups":[3.0]}').ok, false)
  assert.equal(parseTargetText('vip', '{"groups":[3e2]}').ok, false)
  assert.equal(parseTargetText('vip', '{"groups":[3.5]}').ok, false)
  assert.equal(parseTargetText('vip', '{"groups":["3"]}').ok, false)
  assert.equal(parseTargetText('vip', '{"groups":[true]}').ok, false)
  assert.equal(parseTargetText('vip', '{"groups":[null]}').ok, false)
  // int64 越界大整数拒绝（服务端 strconv.ParseInt(…,64) 失败）
  assert.equal(parseTargetText('vip', '{"groups":[99999999999999999999999]}').ok, false)
  // 裸整数合法（含 int64 上界内）
  assert.deepEqual(parseTargetText('vip', '{"groups":[3]}'), { ok: true, value: { groups: [3] } })
  // int64 上界与无损往返：> 2^53 的裸整数在 JSON.parse 后可能被浮点舍入（2^63-1 →
  // 2^63），提交后服务端 strconv.ParseInt 必然 422，前端须先拒绝（P1 修复）。
  assert.equal(parseTargetText('vip', '{"groups":[9223372036854775807]}').ok, false) // 2^63-1 舍入
  assert.equal(parseTargetText('vip', '{"groups":[9223372036854775808]}').ok, false) // 2^63 超 int64
  // 恰好能无损往返的 2^53 仍通过（JSON.parse→stringify 不变）
  assert.deepEqual(
    parseTargetText('vip', '{"groups":[9007199254740992]}'),
    { ok: true, value: { groups: [9007199254740992] } }
  )
})

test('parseTargetText：scene=vip 重复键按 last-wins 校验（P1 修复）', () => {
  // Go json.Unmarshal 与 JS JSON.parse 对重复键都取最后一次，前端必须校验同样的值。
  // 前一个 [3] 合法但后一个 [2] 非法：提交的是 [2]，后端 422，前端须拒绝。
  assert.equal(parseTargetText('vip', '{"groups":[3],"groups":[2]}').ok, false)
  // 后一个 [4] 合法：提交 [4]，后端接受，前端放行。
  assert.deepEqual(
    parseTargetText('vip', '{"groups":[2],"groups":[4]}'),
    { ok: true, value: { groups: [4] } }
  )
})

test('parseTargetText：null 文本在所有场景下等价于不设限（P2 对齐）', () => {
  // 后端 targetField(nil)→""、validateTarget 对 "" 直通，故 target:null 对 vip/recharge
  // 同样放行。前端不再把 "null" 当非法 JSON。
  assert.deepEqual(parseTargetText('vip', 'null'), { ok: true, value: null })
  assert.deepEqual(parseTargetText('recharge', 'null'), { ok: true, value: null })
  assert.deepEqual(parseTargetText('all', 'null'), { ok: true, value: null })
})

// ---- validateCouponField ----

test('validateCouponField：name 必填且 ≤100 码点', () => {
  assert.equal(validateCouponField('name', '').ok, false)
  assert.equal(validateCouponField('name', '  ').ok, false)
  assert.equal(validateCouponField('name', '满减券').ok, true)
  assert.equal(validateCouponField('name', 'x'.repeat(101)).ok, false)
  assert.equal(validateCouponField('name', 'x'.repeat(100)).ok, true)
})

test('validateCouponField：type 仅 amount/discount', () => {
  assert.equal(validateCouponField('type', 'amount').ok, true)
  assert.equal(validateCouponField('type', 'discount').ok, true)
  assert.equal(validateCouponField('type', 'x').ok, false)
})

test('validateCouponField：value 依赖 type（amount>0 / discount∈(0,1)）', () => {
  assert.equal(validateCouponField('value', '10.00', { type: 'amount' }).ok, true)
  assert.equal(validateCouponField('value', '0', { type: 'amount' }).ok, false)
  assert.equal(validateCouponField('value', '0.9', { type: 'discount' }).ok, true)
  assert.equal(validateCouponField('value', '1.5', { type: 'discount' }).ok, false)
  assert.equal(validateCouponField('value', '0', { type: 'discount' }).ok, false)
  assert.equal(validateCouponField('value', 'abc', { type: 'amount' }).ok, false)
  assert.equal(validateCouponField('value', '10', { type: 'unknown' }).ok, false)
})

test('validateCouponField：min_price 空/非负小数', () => {
  assert.equal(validateCouponField('min_price', '').ok, true)
  assert.equal(validateCouponField('min_price', '0.00').ok, true)
  assert.equal(validateCouponField('min_price', '50').ok, true)
  assert.equal(validateCouponField('min_price', '-1').ok, false)
  assert.equal(validateCouponField('min_price', 'abc').ok, false)
})

test('validateCouponField：scene 仅 all/recharge/vip；total ≥0 整数', () => {
  assert.equal(validateCouponField('scene', 'all').ok, true)
  assert.equal(validateCouponField('scene', 'x').ok, false)
  assert.equal(validateCouponField('total', 0).ok, true)
  assert.equal(validateCouponField('total', 100).ok, true)
  assert.equal(validateCouponField('total', -1).ok, false)
  assert.equal(validateCouponField('total', 1.5).ok, false)
  // P2 收紧：total 不接受字符串/布尔（服务端只认 JSON 整数）
  assert.equal(validateCouponField('total', '100').ok, false)
  assert.equal(validateCouponField('total', true).ok, false)
  assert.equal(validateCouponField('total', null).ok, true) // 空 = 默认 0
  assert.equal(validateCouponField('total', '').ok, true)
})

test('validateCouponField：total int64 溢出拒绝（P1 修复）', () => {
  // 服务端 intField 用 json.Number.Int64()，超 int64 上限 → 422。
  assert.equal(validateCouponField('total', 100000000000000000000).ok, false) // 1e20 超界
  assert.equal(validateCouponField('total', 9223372036854775808).ok, false) // 2^63 超界
  assert.equal(validateCouponField('total', 9007199254740991).ok, true) // MAX_SAFE_INTEGER 界内
})

test('validateCouponField：target 依赖 scene；start_at/end_at 格式；status 0/1', () => {
  assert.equal(validateCouponField('target', '', { scene: 'all' }).ok, true)
  assert.equal(validateCouponField('target', '{bad', { scene: 'all' }).ok, false)
  assert.equal(validateCouponField('target', '123', { scene: 'all' }).ok, false) // 标量拒绝
  assert.equal(validateCouponField('target', '{"groups":[3]}', { scene: 'vip' }).ok, true)
  assert.equal(validateCouponField('target', '{"groups":[1]}', { scene: 'vip' }).ok, false)
  assert.equal(validateCouponField('target', '{"groups":[3.0]}', { scene: 'vip' }).ok, false)
  assert.equal(validateCouponField('start_at', '2026-12-01 00:00:00').ok, true)
  assert.equal(validateCouponField('start_at', '2026-02-30 00:00:00').ok, false)
  assert.equal(validateCouponField('start_at', 'bad').ok, false)
  assert.equal(validateCouponField('status', 1).ok, true)
  assert.equal(validateCouponField('status', 2).ok, false)
})

// ---- buildCouponPayload ----

const validForm = () => ({
  name: '满50减10',
  type: 'amount',
  value: '10.00',
  min_price: '50.00',
  scene: 'all',
  target: '',
  total: 100,
  start_at: '',
  end_at: '',
  status: 1
})

test('buildCouponPayload：合法满减表单构造载荷（含 target=null、min_price 默认）', () => {
  const { ok, payload, errors } = buildCouponPayload(validForm())
  assert.equal(ok, true, errors && errors[0] && errors[0].message)
  assert.deepEqual(payload, {
    name: '满50减10',
    type: 'amount',
    value: '10.00',
    min_price: '50.00',
    scene: 'all',
    target: null,
    total: 100,
    status: 1
  })
})

test('buildCouponPayload：折扣 + 会员 target + 时间窗', () => {
  const { ok, payload } = buildCouponPayload({
    name: '会员折扣',
    type: 'discount',
    value: '0.9',
    min_price: '',
    scene: 'vip',
    target: '{"groups":[3],"longs":["month"]}',
    total: 0,
    start_at: '2026-12-01 00:00:00',
    end_at: '2026-12-31 23:59:59',
    status: 0
  })
  assert.equal(ok, true)
  assert.equal(payload.type, 'discount')
  assert.equal(payload.value, '0.9')
  assert.equal(payload.min_price, '0.00') // 空 → 默认 0.00
  assert.deepEqual(payload.target, { groups: [3], longs: ['month'] })
  assert.equal(payload.status, 0)
  assert.equal(payload.start_at, '2026-12-01 00:00:00')
  assert.equal(payload.end_at, '2026-12-31 23:59:59')
})

test('buildCouponPayload：非法字段返回 errors（拒绝不误写）', () => {
  const res = buildCouponPayload({ ...validForm(), value: '0.00' }) // amount 零值
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'value'))

  const res2 = buildCouponPayload({ ...validForm(), name: '' })
  assert.equal(res2.ok, false)
  assert.ok(res2.errors.some((e) => e.field === 'name'))
})

test('buildCouponPayload：start_at >= end_at 拒绝', () => {
  const res = buildCouponPayload({
    ...validForm(),
    start_at: '2026-12-31 23:59:59',
    end_at: '2026-12-31 23:59:59'
  })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'start_at'))
})

test('buildCouponPayload：scene=all 标量 target 拒绝（P1 修复）', () => {
  const res = buildCouponPayload({ ...validForm(), scene: 'all', target: '123' })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'target'))
})

test('buildCouponPayload：不存在时刻的时间拒绝（P1 修复）', () => {
  const res = buildCouponPayload({ ...validForm(), start_at: '2026-02-30 00:00:00' })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'start_at'))
})

test('buildCouponPayload：total 字符串/布尔拒绝（P2 收紧）', () => {
  const resStr = buildCouponPayload({ ...validForm(), total: '100' })
  assert.equal(resStr.ok, false)
  assert.ok(resStr.errors.some((e) => e.field === 'total'))
  const resBool = buildCouponPayload({ ...validForm(), total: true })
  assert.equal(resBool.ok, false)
  assert.ok(resBool.errors.some((e) => e.field === 'total'))
})

test('buildCouponPayload：value 整数部分超 int64 拒绝（P1 修复）', () => {
  const res = buildCouponPayload({ ...validForm(), type: 'amount', value: '99999999999999999999' })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'value'))
})

test('buildCouponPayload：total 超 int64 拒绝（P1 修复）', () => {
  const res = buildCouponPayload({ ...validForm(), total: 100000000000000000000 })
  assert.equal(res.ok, false)
  assert.ok(res.errors.some((e) => e.field === 'total'))
})

// ---- buildDeleteManyPayload ----

test('buildDeleteManyPayload：合法 ids；去重由服务端处理', () => {
  assert.deepEqual(buildDeleteManyPayload([1, 2, 3]), { ok: true, ids: [1, 2, 3] })
  assert.deepEqual(buildDeleteManyPayload([1, 1, 1]), { ok: true, ids: [1, 1, 1] })
})

test('buildDeleteManyPayload：空/非法/越界 ids 拒绝', () => {
  assert.equal(buildDeleteManyPayload([]).ok, false)
  assert.equal(buildDeleteManyPayload(undefined).ok, false)
  assert.equal(buildDeleteManyPayload([0]).ok, false)
  assert.equal(buildDeleteManyPayload([-1]).ok, false)
  assert.equal(buildDeleteManyPayload([1.5]).ok, false)
  assert.equal(buildDeleteManyPayload([ID_MAX + 1]).ok, false)
  assert.equal(buildDeleteManyPayload(new Array(BATCH_MAX + 1).fill(1)).ok, false)
})

test('buildDeleteManyPayload：字符串/布尔 id 拒绝（P2 收紧）', () => {
  assert.equal(buildDeleteManyPayload(['1']).ok, false)
  assert.equal(buildDeleteManyPayload([true]).ok, false)
  assert.equal(buildDeleteManyPayload([1, '2']).ok, false)
  assert.equal(buildDeleteManyPayload([NaN]).ok, false)
  assert.equal(buildDeleteManyPayload([Infinity]).ok, false)
})
