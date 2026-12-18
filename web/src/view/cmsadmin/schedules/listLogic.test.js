import test from 'node:test'
import assert from 'node:assert/strict'

import {
  FREQ_EVERY_CYCLE,
  FREQ_DAILY_AT,
  FREQ_HOURLY_AT,
  RUN_STATUS_RUNNING,
  RUN_STATUS_SUCCESS,
  RUN_STATUS_FAILED,
  PERMISSION_DENIED_MSG,
  SCHEDULE_FIELDS,
  RUN_FIELDS,
  normalizeFrequency,
  formatFrequency,
  parseHHMM,
  nextRunAt,
  formatDateTime,
  normalizeRun,
  runStatusLabel,
  runStatusTagType,
  normalizeSchedule,
  parseListData,
  parseGvaListResponse,
  parseHttpError,
  createListModel,
  formatErrorTitle
} from './listLogic.js'

// Synthetic only — the envelopes mirror the Go server's GET /admin/schedules
// output (api/v1/schedules/schedules.go scheduleItemView), not any real data.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })

const gvaItems = (items) => gvaOk({ items })

const run = (overrides = {}) => ({
  id: 1,
  schedule_key: 'buffer_flush',
  trigger_type: 'manual',
  status: RUN_STATUS_SUCCESS,
  admin_id: 42,
  started_at: '2026-01-15 10:00:00',
  finished_at: '2026-01-15 10:00:05',
  output: 'ok',
  ...overrides
})

const row = (overrides = {}) => ({
  key: 'buffer_flush',
  command: 'buffer:flush-all',
  description: 'flush all async count buffers into business tables',
  frequency: { type: FREQ_EVERY_CYCLE, interval_seconds: 60 },
  enabled: true,
  toggleable: false,
  last_run: run(),
  ...overrides
})

// A fixed instant for deterministic next_run_at assertions (a Thursday).
const NOW = new Date(2026, 0, 15, 9, 30, 45) // 2026-01-15 09:30:45 local

// ---- contract constants ------------------------------------------------------

test('contract constants mirror the v11 registry/run shapes', () => {
  assert.equal(FREQ_EVERY_CYCLE, 'every_cycle')
  assert.equal(FREQ_DAILY_AT, 'daily_at')
  assert.equal(FREQ_HOURLY_AT, 'hourly_at')
  assert.equal(RUN_STATUS_RUNNING, 'running')
  assert.equal(RUN_STATUS_SUCCESS, 'success')
  assert.equal(RUN_STATUS_FAILED, 'failed')
  assert.deepEqual(SCHEDULE_FIELDS, ['key', 'command', 'description', 'frequency', 'enabled', 'toggleable', 'last_run'])
  assert.deepEqual(RUN_FIELDS, ['id', 'schedule_key', 'trigger_type', 'status', 'admin_id', 'started_at', 'finished_at', 'output'])
})

// ---- frequency normalization -------------------------------------------------

test('normalizeFrequency whitelists the three frequency fields (omitempty-like)', () => {
  // The Go JSON tags are omitempty, so a frequency only carries the keys that
  // apply to its type; the normalizer mirrors that (absent keys stay absent).
  assert.deepEqual(normalizeFrequency({ type: FREQ_EVERY_CYCLE, interval_seconds: 60 }), {
    type: FREQ_EVERY_CYCLE,
    interval_seconds: 60
  })
  assert.deepEqual(normalizeFrequency({ type: FREQ_DAILY_AT, time: '04:00' }), {
    type: FREQ_DAILY_AT,
    time: '04:00'
  })
  assert.deepEqual(normalizeFrequency({ type: FREQ_HOURLY_AT, minute: 20 }), {
    type: FREQ_HOURLY_AT,
    minute: 20
  })
})

test('normalizeFrequency drops unknown columns and safe-defaults non-objects', () => {
  const out = normalizeFrequency({ type: FREQ_DAILY_AT, time: '04:00', evil: 'x' })
  assert.ok(!('evil' in out))
  assert.deepEqual(normalizeFrequency(null), { type: '' })
  assert.deepEqual(normalizeFrequency('x'), { type: '' })
})

test('formatFrequency renders every_cycle/daily_at/hourly_at and fallbacks', () => {
  assert.equal(formatFrequency({ type: FREQ_EVERY_CYCLE, interval_seconds: 60 }), '每轮执行（约 60 秒）')
  assert.equal(formatFrequency({ type: FREQ_EVERY_CYCLE, interval_seconds: 0 }), '每轮执行')
  assert.equal(formatFrequency({ type: FREQ_DAILY_AT, time: '04:00' }), '每天 04:00')
  assert.equal(formatFrequency({ type: FREQ_DAILY_AT }), '每天（时刻未知）')
  assert.equal(formatFrequency({ type: FREQ_HOURLY_AT, minute: 5 }), '每小时第 05 分')
  assert.equal(formatFrequency({ type: FREQ_HOURLY_AT }), '每小时（分钟未知）')
  assert.equal(formatFrequency(null), '—')
  assert.equal(formatFrequency({ type: 'unknown' }), '未知（unknown）')
})

// ---- next_run_at derivation (positive examples) ------------------------------

test('parseHHMM parses valid wall-clock times and rejects invalid ones', () => {
  assert.deepEqual(parseHHMM('04:00'), [4, 0])
  assert.deepEqual(parseHHMM('23:59'), [23, 59])
  assert.equal(parseHHMM('24:00'), null)
  assert.equal(parseHHMM('4:60'), null)
  assert.equal(parseHHMM('4:00:00'), null)
  assert.equal(parseHHMM('0400'), null)
  assert.equal(parseHHMM(''), null)
  assert.equal(parseHHMM(null), null)
})

test('nextRunAt returns null for every_cycle and unknown types (no independent time)', () => {
  assert.equal(nextRunAt({ type: FREQ_EVERY_CYCLE, interval_seconds: 60 }, NOW), null)
  assert.equal(nextRunAt({ type: 'unknown' }, NOW), null)
  assert.equal(nextRunAt(null, NOW), null)
})

test('nextRunAt daily_at computes the next HH:MM (today if later, else tomorrow)', () => {
  // 09:30 now → today 12:00 is still ahead.
  assert.equal(nextRunAt({ type: FREQ_DAILY_AT, time: '12:00' }, NOW), '2026-01-15 12:00:00')
  // 04:00 already passed today → tomorrow.
  assert.equal(nextRunAt({ type: FREQ_DAILY_AT, time: '04:00' }, NOW), '2026-01-16 04:00:00')
  // Exactly now (same minute) → tomorrow (strictly after now).
  assert.equal(nextRunAt({ type: FREQ_DAILY_AT, time: '09:30' }, NOW), '2026-01-16 09:30:00')
  // Invalid time → null.
  assert.equal(nextRunAt({ type: FREQ_DAILY_AT, time: '99:99' }, NOW), null)
})

test('nextRunAt hourly_at computes the next minute-of-hour', () => {
  // 09:30 now → today 09:45 is ahead.
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT, minute: 45 }, NOW), '2026-01-15 09:45:00')
  // Minute 20 already passed this hour → next hour.
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT, minute: 20 }, NOW), '2026-01-15 10:20:00')
  // Exactly the current minute (30) → next hour (strictly after now).
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT, minute: 30 }, NOW), '2026-01-15 10:30:00')
})

test('nextRunAt hourly_at rejects out-of-range minute', () => {
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT, minute: 60 }, NOW), null)
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT, minute: -1 }, NOW), null)
  assert.equal(nextRunAt({ type: FREQ_HOURLY_AT }, NOW), null)
})

test('formatDateTime renders the v11 Y-m-d H:i:s string', () => {
  assert.equal(formatDateTime(new Date(2026, 0, 15, 9, 30, 45)), '2026-01-15 09:30:45')
  assert.equal(formatDateTime(new Date(2026, 11, 1, 0, 5, 9)), '2026-12-01 00:05:09')
})

// ---- run normalization & display ---------------------------------------------

test('normalizeRun whitelists run fields and never invents columns', () => {
  const out = normalizeRun(run({ extra: 'x', secret: 'y' }))
  assert.equal(out.id, 1)
  assert.equal(out.schedule_key, 'buffer_flush')
  assert.equal(out.trigger_type, 'manual')
  assert.equal(out.status, RUN_STATUS_SUCCESS)
  assert.equal(out.admin_id, 42)
  assert.equal(out.started_at, '2026-01-15 10:00:00')
  assert.equal(out.finished_at, '2026-01-15 10:00:05')
  assert.equal(out.output, 'ok')
  assert.ok(!('extra' in out))
  assert.ok(!('secret' in out))
})

test('normalizeRun preserves null admin_id/finished_at/output', () => {
  const out = normalizeRun({ id: 2, schedule_key: 'k', trigger_type: 'manual', status: RUN_STATUS_RUNNING, admin_id: null, started_at: 'x', finished_at: null, output: null })
  assert.equal(out.admin_id, null)
  assert.equal(out.finished_at, null)
  assert.equal(out.output, null)
})

test('normalizeRun returns null for non-object rows', () => {
  assert.equal(normalizeRun(null), null)
  assert.equal(normalizeRun('x'), null)
})

test('runStatusLabel maps running/success/failed and unknown verbatim', () => {
  assert.equal(runStatusLabel(RUN_STATUS_RUNNING), '运行中')
  assert.equal(runStatusLabel(RUN_STATUS_SUCCESS), '成功')
  assert.equal(runStatusLabel(RUN_STATUS_FAILED), '失败')
  assert.equal(runStatusLabel('crashed'), 'crashed')
  assert.equal(runStatusLabel(undefined), '未知')
})

test('runStatusTagType maps statuses to el-tag types', () => {
  assert.equal(runStatusTagType(RUN_STATUS_RUNNING), 'warning')
  assert.equal(runStatusTagType(RUN_STATUS_SUCCESS), 'success')
  assert.equal(runStatusTagType(RUN_STATUS_FAILED), 'danger')
  assert.equal(runStatusTagType('other'), 'info')
})

// ---- schedule row normalization ----------------------------------------------

test('normalizeSchedule whitelists the registry row and never invents columns', () => {
  const out = normalizeSchedule(row({ command_class: 'X', secret: 'y', enabled: true, toggleable: false }))
  assert.equal(out.key, 'buffer_flush')
  assert.equal(out.command, 'buffer:flush-all')
  assert.equal(out.description, 'flush all async count buffers into business tables')
  assert.equal(out.enabled, true)
  assert.equal(out.toggleable, false)
  assert.ok(out.last_run)
  assert.ok(!('command_class' in out))
  assert.ok(!('secret' in out))
  assert.deepEqual(Object.keys(out).sort(), SCHEDULE_FIELDS.slice().sort())
})

test('normalizeSchedule maps last_run null to null and safe-defaults missing fields', () => {
  const withNull = normalizeSchedule(row({ last_run: null }))
  assert.equal(withNull.last_run, null)
  const bare = normalizeSchedule({ key: 'k' })
  assert.equal(bare.command, '')
  assert.equal(bare.description, '')
  assert.equal(bare.enabled, false)
  assert.equal(bare.toggleable, false)
  assert.equal(bare.last_run, null)
})

test('normalizeSchedule returns null for non-object rows', () => {
  assert.equal(normalizeSchedule(null), null)
  assert.equal(normalizeSchedule('x'), null)
  assert.equal(normalizeSchedule(undefined), null)
})

// ---- GVA envelope parsing ----------------------------------------------------

test('parseGvaListResponse parses the GVA success envelope (unpaginated items)', () => {
  const res = parseGvaListResponse(gvaItems([row()]))
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 1)
  assert.equal(res.items[0].key, 'buffer_flush')
  assert.equal(res.items[0].frequency.type, FREQ_EVERY_CYCLE)
  assert.equal(res.items[0].last_run.status, RUN_STATUS_SUCCESS)
})

test('parseGvaListResponse maps code===7 + 权限不足 (Casbin, HTTP 200) to forbidden', () => {
  const res = parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
  assert.equal(res.httpStatus, 200)
})

test('parseGvaListResponse maps a machine-coded business error to its code', () => {
  const res = parseGvaListResponse({ code: 7, data: { error: 'validation_failed' }, msg: '参数校验失败' }, 200)
  assert.equal(res.ok, false)
  assert.equal(res.code, 'validation_failed')
  assert.equal(res.message, '参数校验失败')
})

test('parseGvaListResponse handles a raw axios response (body without numeric code)', () => {
  const raw = { status: 200, data: { items: [row()] } }
  assert.equal(parseGvaListResponse(raw).ok, true)
  assert.equal(parseGvaListResponse({ status: 200, data: {} }).ok, false)
  assert.equal(parseGvaListResponse(null).code, 'invalid_response')
})

test('parseListData is strict: missing items is invalid, not empty success', () => {
  assert.equal(parseListData({ status: 'ok' }).ok, false)
  assert.equal(parseListData({ items: 'x' }).ok, false)
  assert.equal(parseListData({ items: [] }).ok, true)
  assert.equal(parseListData(null).ok, false)
  // A paginated sibling shape must NOT be accepted (this endpoint is unpaginated).
  assert.equal(parseListData({ items: [], pagination: {} }).ok, true) // items present → ok
  assert.equal(parseListData({ pagination: {} }).ok, false)
})

test('parseListData drops malformed rows but keeps valid ones', () => {
  const res = parseListData({ items: [row(), null, 'bad', row({ key: 'update_check' })] })
  assert.equal(res.ok, true)
  assert.equal(res.items.length, 2)
  assert.deepEqual(res.items.map((r) => r.key), ['buffer_flush', 'update_check'])
})

// ---- HTTP error mapping ------------------------------------------------------

test('parseHttpError maps the GVA error envelope (403 forbidden with machine code)', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: PERMISSION_DENIED_MSG } } })
  assert.equal(res.ok, false)
  assert.equal(res.code, 'forbidden')
  assert.equal(res.message, PERMISSION_DENIED_MSG)
  assert.equal(res.httpStatus, 403)
})

test('parseHttpError maps 401 JWT (data=null) to unauthorized', () => {
  const res = parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未登录或身份无效' } } })
  assert.equal(res.code, 'unauthorized')
  assert.equal(res.message, '未登录或身份无效')
})

test('parseHttpError maps 403 without machine code via HTTP status', () => {
  const res = parseHttpError({ response: { status: 403, data: { code: 7, data: {}, msg: PERMISSION_DENIED_MSG } } })
  assert.equal(res.code, 'forbidden')
})

test('parseHttpError maps non-GVA bodies and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 404, data: 'not found' } }).code, 'http_404')
  assert.equal(parseHttpError({ response: { status: 422, data: {} } }).code, 'validation_failed')
  assert.equal(parseHttpError({}).code, 'network')
  assert.equal(parseHttpError({}).httpStatus, 0)
})

// ---- List state machine ------------------------------------------------------

test('list model transitions loading → success with items', async () => {
  const calls = []
  const model = createListModel({
    fetchList: async () => {
      calls.push(1)
      return parseGvaListResponse(gvaItems([row()]))
    }
  })
  assert.equal(model.state.phase, 'idle')
  const p = model.load()
  assert.equal(model.state.phase, 'loading')
  await p
  assert.equal(model.state.phase, 'success')
  assert.equal(model.state.items.length, 1)
  assert.equal(calls.length, 1)
})

test('list model transitions loading → empty for zero items', async () => {
  const model = createListModel({
    fetchList: async () => parseGvaListResponse(gvaItems([]))
  })
  await model.load()
  assert.equal(model.state.phase, 'empty')
  assert.equal(model.state.items.length, 0)
})

test('list model maps a GVA forbidden result to the forbidden (permission) state', async () => {
  const model = createListModel({
    fetchList: async () => parseGvaListResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG }, 200)
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps a thrown 403 rejection to forbidden', async () => {
  const model = createListModel({
    fetchList: async () => {
      throw { response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: PERMISSION_DENIED_MSG } } }
    }
  })
  await model.load()
  assert.equal(model.state.phase, 'forbidden')
  assert.equal(model.state.error.code, 'forbidden')
})

test('list model maps other failures to the error state', async () => {
  const model = createListModel({ fetchList: async () => { throw {} } })
  await model.load()
  assert.equal(model.state.phase, 'error')
  assert.equal(model.state.error.code, 'network')
})

// ---- display helpers ---------------------------------------------------------

test('formatErrorTitle renders the GVA msg and a fallback', () => {
  assert.equal(formatErrorTitle({ code: 'network', message: '网络请求失败' }), '网络请求失败')
  assert.equal(formatErrorTitle({ code: 'forbidden', message: PERMISSION_DENIED_MSG }), PERMISSION_DENIED_MSG)
  assert.equal(formatErrorTitle(null), '加载失败')
  assert.equal(formatErrorTitle({ code: 'x' }), '加载失败')
})
