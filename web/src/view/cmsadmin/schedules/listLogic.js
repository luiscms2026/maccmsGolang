// CMS admin schedules list logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of `GET /admin/schedules` (v11 `app/admin/controller/
// Schedule.php::index()` → `ScheduleService::list()`, trace V39565,
// 16-jobs.md A 核心功能). The endpoint takes **no** query parameters (the
// registry list is unpaginated: v11 `ApiResponse::ok(['items' => ...])`, and
// the Go adapter `api/v1/schedules/schedules.go` `List` returns
// `response.OkWithData(gin.H{"items": out})`), and returns one row per
// explicitly-registered scheduled task with the whitelisted columns below.
//
// The management endpoint runs behind the GVA interceptor
// (`server/model/common/response` + `web/src/utils/request.js`), whose envelope
// is `{code, data, msg}` (code===0 success, code===7 error). The `data` payload
// is `{items: [...]}` — NOT the paginated `{items, pagination}` shape used by
// the paginated sibling endpoints. The v11 shared `{status,error,message,
// trace_id}` envelope is the *frontend* /public-API shape and must NOT be mixed
// in here.
//
// The Go service deliberately omits `next_run_at` (see the comment in
// `api/v1/schedules/schedules.go` `scheduleItemView`), so this module derives
// it as a **pure function of the server-returned `frequency`** — exactly the
// same `nextRunAt()` arithmetic v11 `ScheduleService::nextRunAt()` applies
// server-side (`every_cycle` → null, `daily_at` → next HH:MM, `hourly_at` →
// next minute). It is a presentation derivation from real server data, never a
// fabricated schedule entry or run record. Because the Go service has not
// modeled the server-side field yet, the derived value is computed in the
// browser's local time and is labeled 预计 (estimated) in the UI.
//
// Everything is injectable and pure data so the list can be driven and tested
// with node:test without the network, a real store or Element Plus. No schedule
// data is fabricated anywhere in this module.

// ---- Frequency types (v11 ScheduleTick::KNOWN_FREQUENCY_TYPES) -------------

export const FREQ_EVERY_CYCLE = 'every_cycle'
export const FREQ_DAILY_AT = 'daily_at'
export const FREQ_HOURLY_AT = 'hourly_at'

// ---- Run status values (v11 RunJob / Go schedule.RunStatus*) ----------------

export const RUN_STATUS_RUNNING = 'running'
export const RUN_STATUS_SUCCESS = 'success'
export const RUN_STATUS_FAILED = 'failed'

// Schedule registry row shape (v11 ScheduleService::list / Go
// scheduleItemView). Listed so the page and tests share one source of truth for
// the field names; any other column is never invented by the normalizer.
// `next_run_at` is intentionally absent: the Go service does not return it.
export const SCHEDULE_FIELDS = Object.freeze([
  'key',
  'command',
  'description',
  'frequency',
  'enabled',
  'toggleable',
  'last_run'
])

// Run view shape (v11 ScheduleService::formatRun / Go runView).
export const RUN_FIELDS = Object.freeze([
  'id',
  'schedule_key',
  'trigger_type',
  'status',
  'admin_id',
  'started_at',
  'finished_at',
  'output'
])

// The exact GVA Casbin denial message (server/middleware/casbin_rbac.go and the
// coarse-point denial text in api/v1/schedules.ScheduleApi.writeError). A
// code===7 response with this message (and the machine code `forbidden`) is a
// permission denial, not a generic business failure.
export const PERMISSION_DENIED_MSG = '权限不足'

// ---- Primitive helpers -------------------------------------------------------

const isObject = (v) => v !== null && typeof v === 'object'

const asString = (v) => {
  if (typeof v === 'string') return v
  if (v === null || v === undefined) return ''
  return String(v)
}

const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

const asBool = (v) => v === true || v === 1 || v === '1'

// pad2 left-pads a number to two digits (minute/second rendering).
function pad2(n) {
  return String(n).padStart(2, '0')
}

// formatDateTime renders a Date as the v11 datetime string `Y-m-d H:i:s` in
// local time (mirroring PHP date('Y-m-d H:i:s')). Used only for the derived
// next_run_at display and test assertions.
export function formatDateTime(d) {
  return (
    `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ` +
    `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
  )
}

// ---- Frequency normalization & display --------------------------------------

// normalizeFrequency whitelists the frequency descriptor to the three contract
// fields, coercing each to a safe value. Unknown/absent types pass through as
// their raw string so the UI can render an explicit "未知" instead of crashing;
// interval_seconds/time/minute are typed-or-absent (mirroring the Go omitempty
// JSON tags).
export function normalizeFrequency(freq) {
  if (!isObject(freq)) return { type: '' }
  const out = { type: asString(freq.type) }
  if (freq.interval_seconds !== undefined && freq.interval_seconds !== null) {
    out.interval_seconds = asInt(freq.interval_seconds)
  }
  if (freq.time !== undefined && freq.time !== null) {
    out.time = asString(freq.time)
  }
  if (freq.minute !== undefined && freq.minute !== null) {
    out.minute = asInt(freq.minute)
  }
  return out
}

// formatFrequency renders the frequency descriptor for display, mirroring v11
// admin-ui formatFrequency (api/schedules.ts). The scheduler is a ~60s shell
// loop, not cron: every_cycle runs every tick with no independent next time;
// daily_at/hourly_at have a concrete hit time.
export function formatFrequency(freq) {
  const f = normalizeFrequency(freq)
  if (f.type === FREQ_EVERY_CYCLE) {
    const sec = f.interval_seconds
    return sec > 0 ? `每轮执行（约 ${sec} 秒）` : '每轮执行'
  }
  if (f.type === FREQ_DAILY_AT) {
    return f.time ? `每天 ${f.time}` : '每天（时刻未知）'
  }
  if (f.type === FREQ_HOURLY_AT) {
    return Number.isInteger(f.minute) && f.minute >= 0
      ? `每小时第 ${pad2(f.minute)} 分`
      : '每小时（分钟未知）'
  }
  if (!f.type) return '—'
  return `未知（${f.type}）`
}

// ---- next_run_at derivation (pure) ------------------------------------------

// parseHHMM parses the daily_at "HH:MM" string into [hour, minute], or null
// when it is not a valid 24h wall-clock time. Mirrors v11's explode(':').
export function parseHHMM(time) {
  if (typeof time !== 'string') return null
  const m = /^(\d{1,2}):(\d{1,2})$/.exec(time.trim())
  if (!m) return null
  const hour = Number(m[1])
  const minute = Number(m[2])
  if (!Number.isInteger(hour) || hour < 0 || hour > 23) return null
  if (!Number.isInteger(minute) || minute < 0 || minute > 59) return null
  return [hour, minute]
}

// nextDailyAt returns the next occurrence of the daily HH:MM wall-clock time
// strictly after `now`, as a `Y-m-d H:i:s` string. Mirrors v11 nextDailyAt().
function nextDailyAt(time, now) {
  const hm = parseHHMM(time)
  if (!hm) return null
  const candidate = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate(),
    hm[0],
    hm[1],
    0,
    0
  )
  if (candidate.getTime() <= now.getTime()) {
    candidate.setDate(candidate.getDate() + 1)
  }
  return formatDateTime(candidate)
}

// nextHourlyAt returns the next occurrence of the hourly minute (0-59) strictly
// after `now`, as a `Y-m-d H:i:s` string. Mirrors v11 nextHourlyAt().
function nextHourlyAt(minute, now) {
  if (!Number.isInteger(minute) || minute < 0 || minute > 59) return null
  const candidate = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate(),
    now.getHours(),
    minute,
    0,
    0
  )
  if (candidate.getTime() <= now.getTime()) {
    candidate.setHours(candidate.getHours() + 1)
  }
  return formatDateTime(candidate)
}

// nextRunAt derives the next estimated run time from a frequency descriptor.
// every_cycle (and unknown types) have no independent next time → null;
// daily_at/hourly_at yield the next wall-clock hit strictly after `now`. This
// mirrors v11 ScheduleService::nextRunAt() (every_cycle → null, default → null)
// and is a pure function so tests can pin the arithmetic with a fixed `now`.
export function nextRunAt(freq, now = new Date()) {
  const f = normalizeFrequency(freq)
  if (f.type === FREQ_DAILY_AT) return nextDailyAt(f.time, now)
  if (f.type === FREQ_HOURLY_AT) return nextHourlyAt(f.minute, now)
  return null
}

// ---- Run normalization & display --------------------------------------------

// normalizeRun maps one server run row to typed fields with safe defaults, so a
// missing/null field can never crash the renderer, and unknown columns are never
// surfaced. Returns null for a non-object row.
export function normalizeRun(run) {
  if (!isObject(run)) return null
  return {
    id: asInt(run.id),
    schedule_key: asString(run.schedule_key),
    trigger_type: asString(run.trigger_type),
    status: asString(run.status),
    admin_id: run.admin_id === null || run.admin_id === undefined ? null : asInt(run.admin_id),
    started_at: asString(run.started_at),
    finished_at: run.finished_at === null || run.finished_at === undefined ? null : asString(run.finished_at),
    output: run.output === null || run.output === undefined ? null : asString(run.output)
  }
}

// runStatusLabel maps a run status to display text (v11 admin-ui
// SCHEDULE_RUN_STATUS_TEXT). Unknown statuses are shown verbatim so a future
// status is never silently dropped.
export function runStatusLabel(status) {
  const s = asString(status)
  if (s === RUN_STATUS_RUNNING) return '运行中'
  if (s === RUN_STATUS_SUCCESS) return '成功'
  if (s === RUN_STATUS_FAILED) return '失败'
  return s || '未知'
}

// runStatusTagType maps a run status to the Element Plus el-tag type.
export function runStatusTagType(status) {
  const s = asString(status)
  if (s === RUN_STATUS_RUNNING) return 'warning'
  if (s === RUN_STATUS_SUCCESS) return 'success'
  if (s === RUN_STATUS_FAILED) return 'danger'
  return 'info'
}

// ---- Schedule row normalization ---------------------------------------------

// normalizeSchedule maps one server registry row to typed fields with safe
// defaults. `frequency` is whitelisted via normalizeFrequency, `last_run` is
// normalized (or null), and unknown columns (e.g. command_class) are never
// surfaced. Returns null for a non-object row.
export function normalizeSchedule(row) {
  if (!isObject(row)) return null
  return {
    key: asString(row.key),
    command: asString(row.command),
    description: asString(row.description),
    frequency: normalizeFrequency(row.frequency),
    enabled: asBool(row.enabled),
    toggleable: asBool(row.toggleable),
    last_run: row.last_run === null || row.last_run === undefined ? null : normalizeRun(row.last_run)
  }
}

// ---- Response envelope (GVA management envelope) -----------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

// readMachineError pulls the v11 machine code from the GVA error body's `data`
// (e.g. `{code:7, data:{error:"forbidden"}, msg}`). `data` may be null (JWT
// 401) or an empty object (Casbin denial), in which case there is no code.
function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  return `http_${status}`
}

// parseListData parses the GVA `data` payload — `{items: [...]}` — strictly.
// Missing/non-array `items` is `invalid_response`, never silently degraded to an
// empty success list. Malformed rows are dropped but the list is still returned.
export function parseListData(data) {
  if (!isObject(data)) {
    return makeError('invalid_response', '响应格式不正确', 200)
  }
  if (!Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确（缺少 items）', 200)
  }
  const items = data.items.map(normalizeSchedule).filter((row) => row !== null)
  return { ok: true, items }
}

// parseGvaListResponse parses whatever the shared request layer resolves to for
// a 2xx response:
//   - `{code:0, data:{items:[...]}, msg}` → success list
//   - `{code:7, data:{error}, msg}`             → business error (HTTP 200)
//   - a raw axios `response` (body had no numeric `code`) → parsed defensively
export function parseGvaListResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    // No GVA envelope (e.g. a bare payload). Try the payload directly;
    // parseListData rejects anything that is not {items:[...]}.
    return parseListData(envelope)
  }
  if (envelope.code === 0) {
    return parseListData(envelope.data)
  }
  const machine = readMachineError(envelope.data)
  const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

// parseHttpError maps an axios-style rejection to the same normalized shape.
export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message = typeof data.msg === 'string' && data.msg
      ? data.msg
      : resp.statusText || '请求失败'
    return makeError(machine || statusCode(status), message, status)
  }
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// ---- List state machine (injectable fetch, testable without Vue) -------------

// createListModel drives the loading / empty / error / forbidden states of the
// page. `fetchList` is injected: it receives no query (the endpoint is
// unpaginated and takes no params) and must resolve to the normalized result of
// parseGvaListResponse/parseHttpError. `state` may be supplied by the caller
// (e.g. a Vue `reactive` object) so the model mutates the same object the
// template observes; otherwise a plain object is created (used by the tests).
export function createListModel({ fetchList, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | success | empty | error | forbidden
      items: [],
      error: null // { code, message }
    }

  async function load() {
    state.phase = 'loading'
    state.error = null
    let result
    try {
      result = await fetchList()
    } catch (err) {
      result = parseHttpError(err)
    }
    if (!result.ok) {
      state.items = []
      state.error = { code: result.code, message: result.message }
      // Only an actual permission denial gets the dedicated forbidden state.
      // 401 already redirects to login inside the shared request layer, so it
      // falls back to the generic error state here (defensive only).
      state.phase =
        result.code === 'forbidden' || result.httpStatus === 403
          ? 'forbidden'
          : 'error'
      return state
    }
    state.items = result.items
    state.error = null
    state.phase = result.items.length === 0 ? 'empty' : 'success'
    return state
  }

  return { state, load }
}

// ---- Display helpers ---------------------------------------------------------

// formatErrorTitle composes the alert title shown in the error state.
export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
