// CMS admin member detail / edit / action page logic (pure, no requests, no
// Vue, no DOM).
//
// Frontend mirror of the D08 backend member-management endpoints:
//
//   V25519 GET    /admin/users/{id}            详情 (detail)
//   V25551 PUT    /admin/users/{id}            编辑基础资料 (updateProfile, 19S)
//   V25600 PUT    /admin/users/{id}/status     改状态
//   V25656 PUT    /admin/users/batch-status    批量改状态 (18R)
//   V25759 PUT    /admin/users/{id}/groups     分配会员组与 VIP 到期
//   V25838 PUT    /admin/users/{id}/password   重置密码
//   V25347 DELETE /admin/users                 批量删除 (19S)
//
// The management endpoints run behind the GVA interceptor
// (server/model/common/response + web/src/utils/request.js), whose envelope is
// `{code, data, msg}` (code===0 success, code===7 error); the machine code for
// an error lives in `data.error`. The v11 *public* envelope
// `{status,error,message,trace_id}` is the frontend/public-API shape and must
// NOT be mixed in here (docs/reference/raw/gva.md).
//
// Contract sources (read-only PHP reference):
//   - app/admin/controller/User.php         detail/updateStatus/batchStatus/
//       updateGroups/resetPassword/update/destroy
//   - app/common/service/AdminUserService.php  the authoritative rules below
//   - app/common/validate/UserBatchStatusValidate.php / UserBatchDeleteValidate.php
//   - app/common/util/PasswordPolicy.php / FormatCharGuard.php
//   - server/service/member/admin/admin.go  the Go N087 slice (6 of 7 ops;
//       `PUT /admin/users/{id}` updateProfile is NOT in N087 — see below)
//
// Everything is injectable and pure data so the page can be driven and tested
// without the network, a real store or Element Plus. No member data is
// fabricated anywhere in this module — the detail is the server DTO passed
// through; every write builds a contract-shaped body and lets the server stay
// authoritative for business rules (guest group, group existence/active, the
// paid-group + future vip_end_at boundary, name uniqueness).
//
// NOTE (wiring-phase gap): V25551 `PUT /admin/users/{id}` (编辑基础资料,
// AdminUserService::updateProfile) has no Go service slice yet — N087
// (server/service/member/admin) implements detail/status/batch-status/groups/
// password/batch-delete but explicitly scopes 编辑基础资料 out, and it has no
// `user.edit` permission action for `PUT /admin/users/{id}`. The field
// whitelist and validation rules are frozen here from the PHP reference so the
// frontend stays correct; the integrator must add the backend updateProfile
// slice before wiring this one endpoint.

// ---- Endpoint builders ------------------------------------------------------

export function detailPath(id) {
  return `/admin/users/${id}`
}

export function updateProfilePath(id) {
  return `/admin/users/${id}`
}

export function statusPath(id) {
  return `/admin/users/${id}/status`
}

export const BATCH_STATUS_PATH = '/admin/users/batch-status'

export function groupsPath(id) {
  return `/admin/users/${id}/groups`
}

export function passwordPath(id) {
  return `/admin/users/${id}/password`
}

export const DELETE_PATH = '/admin/users'

// ---- Member status (v11 user.status) ---------------------------------------

export const STATUS_PENDING = 0 // 待激活
export const STATUS_ACTIVE = 1 // 正常
export const STATUS_BANNED = 2 // 封禁

export const STATUS_OPTIONS = Object.freeze([
  { value: STATUS_PENDING, label: '待激活' },
  { value: STATUS_ACTIVE, label: '正常' },
  { value: STATUS_BANNED, label: '封禁' }
])

// ---- Group constants (v11 user_group / AdminUserService) --------------------

export const GUEST_GROUP_ID = 1 // 游客组，禁止分配
export const FREE_GROUP_MAX_ID = 2 // id>2 视为付费组
export const MAX_GROUP_ID = 65535 // user_group.id smallint unsigned

// ---- Field / id bounds ------------------------------------------------------

export const NAME_MAX = 30 // user.name 列宽 + AdminUserService::NAME_MAX_LENGTH
export const EMAIL_MAX = 120 // AdminUserService::EMAIL_MAX_LENGTH
export const TEXT_255_MAX = 255 // portrait/question/answer 列宽
export const QQ_MIN = 5
export const QQ_MAX = 15
export const PHONE_MIN = 5
export const PHONE_MAX = 20
export const PASSWORD_MIN = 8
export const PASSWORD_MAX = 72
export const MAX_BATCH_IDS = 1000
export const MAX_USER_ID = 4294967295 // user.id integer unsigned

// ---- Write payload key whitelists (v11 AdminUserService) --------------------

// PUT /admin/users/{id} 允许的顶层键（ALLOWED_PROFILE_KEYS）。
export const PROFILE_KEYS = Object.freeze([
  'name',
  'nick_name',
  'qq',
  'email',
  'phone',
  'portrait',
  'question',
  'answer'
])

// The subset of PROFILE_KEYS the admin detail endpoint (GET /admin/users/{id})
// actually returns. N087's User DTO and v11 AdminUserService::USER_FIELDS both
// deliberately exclude portrait/question/answer — those columns are write-only
// on the admin read path. The edit form may therefore only prefill and submit
// these fields. Submitting the write-only fields as '' would clear them under
// partial-update semantics, so they must never leak into an edit payload built
// from the detail DTO (this is the regression guard against silent data loss).
export const EDITABLE_PROFILE_FIELDS = Object.freeze([
  'name',
  'nick_name',
  'qq',
  'email',
  'phone'
])

// PUT /admin/users/{id}/groups 允许的顶层键（ALLOWED_GROUPS_KEYS）。
export const GROUPS_KEYS = Object.freeze(['group_ids', 'primary_group_id', 'vip_end_at'])

// PUT /admin/users/{id}/password 允许的顶层键（ALLOWED_PASSWORD_KEYS）。
export const PASSWORD_KEYS = Object.freeze(['new_password'])

// PUT /admin/users/{id}/status 允许的顶层键（ALLOWED_STATUS_KEYS）。
export const STATUS_KEYS = Object.freeze(['status'])

// ---- FormatCharGuard mirror -------------------------------------------------
//
// The server rejects ASCII controls (0x00-0x1F) + DEL (0x7F), U+2028/U+2029,
// and every Unicode Cf format char except ZWNJ (U+200C), ZWJ (U+200D) and soft
// hyphen (U+00AD). The client mirrors the clearly-unsafe subset — ASCII
// controls, DEL, the two line/paragraph separators and the common bidi /
// zero-width / BOM code points. Strictly a client-side pre-check; the server
// stays authoritative.
const DISALLOWED_FORMAT_RE =
  /[\u2028\u2029\u200B\u200E\u200F\u202A-\u202E\u2060\u2066-\u2069\u061C\uFEFF]/

export function hasDisallowedChar(value) {
  if (typeof value !== 'string') return true
  if (DISALLOWED_FORMAT_RE.test(value)) return true
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

// ---- Primitive parsers ------------------------------------------------------

// strict uint: PHP-native int >= 0, or a digit-only string without leading
// zeros (except "0" itself). Returns the number, null when "not set",
// undefined when invalid.
export function parseStrictUint(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw === 'number') {
    return Number.isInteger(raw) && raw >= 0 ? raw : undefined
  }
  if (typeof raw !== 'string') return undefined
  if (!/^\d+$/.test(raw)) return undefined
  if (raw !== '0' && raw[0] === '0') return undefined
  return Number(raw)
}

export function parseUint(raw, min, max) {
  const n = parseStrictUint(raw)
  if (n === null) return null
  if (n === undefined || n < min || n > max) return undefined
  return n
}

// runeLen counts code points (mb_strlen semantics).
function runeLen(s) {
  return Array.from(s).length
}

// byteLength counts UTF-8 bytes (strlen semantics, used by PasswordPolicy).
function byteLength(s) {
  return new TextEncoder().encode(s).length
}

// parseString mirrors assertGuardedString/assertText255: a string trimmed with
// PHP's default charlist, capped at maxLen runes and free of format/control
// chars. `allowEmpty=false` additionally rejects an empty/blank result.
export function parseString(raw, maxLen, allowEmpty = true) {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  if (runeLen(v) > maxLen) return undefined
  if (hasDisallowedChar(v)) return undefined
  if (!allowEmpty && v === '') return undefined
  return v
}

// parseName mirrors AdminUserService::assertGuardedName: non-empty, trimmed,
// <= NAME_MAX runes, free of format/control chars. (The admin name rule is
// looser than the registration `^[A-Za-z0-9_\x{4e00}-\x{9fa5}-]+$` regex —
// the admin path only enforces length + format chars.)
export function parseName(raw) {
  return parseString(raw, NAME_MAX, false)
}

// parseDigits mirrors assertPattern with a ^\d{min,max}$ pattern; empty clears
// the field.
export function parseDigits(raw, min, max) {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  if (v === '') return ''
  const re = new RegExp(`^\\d{${min},${max}}$`)
  return re.test(v) ? v : undefined
}

// parseEmail mirrors assertEmail: empty clears, otherwise <= EMAIL_MAX runes
// and a structurally valid address (FILTER_VALIDATE_EMAIL approximation).
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export function parseEmail(raw) {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  if (v === '') return ''
  if (runeLen(v) > EMAIL_MAX || !EMAIL_RE.test(v)) return undefined
  return v
}

// isStrongPassword mirrors PasswordPolicy::validate: 8-72 bytes, at least one
// letter and at least one digit.
export function isStrongPassword(raw) {
  if (typeof raw !== 'string') return false
  const len = byteLength(raw)
  if (len < PASSWORD_MIN || len > PASSWORD_MAX) return false
  if (!/[A-Za-z]/.test(raw) || !/\d/.test(raw)) return false
  return true
}

// validateIdList mirrors UserBatchStatusValidate / UserBatchDeleteValidate:
// a 1..1000 element list of positive ints <= MAX_USER_ID.
function validateIdList(ids) {
  if (!Array.isArray(ids)) {
    return { ok: false, out: null, message: 'ids 必须是数组' }
  }
  if (ids.length === 0) {
    return { ok: false, out: null, message: 'ids 不能为空' }
  }
  if (ids.length > MAX_BATCH_IDS) {
    return { ok: false, out: null, message: `ids 最多 ${MAX_BATCH_IDS} 项` }
  }
  const out = []
  for (const id of ids) {
    const n = parseUint(id, 1, MAX_USER_ID)
    if (n === null || n === undefined) {
      return { ok: false, out: null, message: 'ids 元素必须是 1..4294967295 的正整数' }
    }
    out.push(n)
  }
  return { ok: true, out, message: null }
}

// ---- Profile payload (V25551 edit basic info) -------------------------------

// buildProfileDraft derives the edit-form draft from a parsed detail DTO. Only
// EDITABLE_PROFILE_FIELDS are included; portrait/question/answer are write-only
// on the admin read path and are deliberately excluded so the form can never
// submit them (an empty submission would clear them). Absent editable fields
// default to ''; name defaults to '' and must be filled before submit
// (buildProfilePayload enforces non-empty).
export function buildProfileDraft(detail = {}) {
  const src = detail && typeof detail === 'object' && !Array.isArray(detail) ? detail : {}
  const draft = {}
  for (const key of EDITABLE_PROFILE_FIELDS) {
    const v = src[key]
    draft[key] = v === null || v === undefined ? '' : String(v)
  }
  return draft
}

// buildProfilePayload validates a form draft and produces the PUT body for
// /admin/users/{id}. Unknown keys are rejected. Every present key is validated
// against the server assert* rules and forwarded; an empty string on the
// optional fields (nick_name/qq/email/phone/portrait/question/answer) clears
// that column (v11 assertNickName/assertPattern/assertEmail/assertText255 all
// return '' for an empty value), while name is required non-empty. A key that
// is absent (or null/undefined) is omitted so the server keeps its current
// value (partial update, v11 updateProfile). The page only ever feeds this a
// draft from buildProfileDraft, so portrait/question/answer are never sent.
export function buildProfilePayload(draft = {}) {
  const errors = []
  const payload = {}
  const keys = Object.keys(draft)
  for (const key of keys) {
    if (!PROFILE_KEYS.includes(key)) {
      errors.push({ field: key, message: `未知编辑字段: ${key}` })
      continue
    }
    const raw = draft[key]
    if (raw === null || raw === undefined) continue // not submitted

    let value
    switch (key) {
      case 'name':
        value = parseName(raw)
        if (value === undefined || value === null) {
          errors.push({ field: 'name', message: '账号名必填，且不超过 30 个字符' })
        }
        break
      case 'nick_name':
        value = parseString(raw, NAME_MAX)
        if (value === undefined) {
          errors.push({ field: 'nick_name', message: '昵称不能超过 30 个字符或含非法字符' })
        }
        break
      case 'qq':
        value = parseDigits(raw, QQ_MIN, QQ_MAX)
        if (value === undefined) {
          errors.push({ field: 'qq', message: `QQ 必须是 ${QQ_MIN}-${QQ_MAX} 位数字` })
        }
        break
      case 'phone':
        value = parseDigits(raw, PHONE_MIN, PHONE_MAX)
        if (value === undefined) {
          errors.push({ field: 'phone', message: `手机号必须是 ${PHONE_MIN}-${PHONE_MAX} 位数字` })
        }
        break
      case 'email':
        value = parseEmail(raw)
        if (value === undefined) {
          errors.push({ field: 'email', message: '邮箱格式不正确' })
        }
        break
      case 'portrait':
      case 'question':
      case 'answer':
        value = parseString(raw, TEXT_255_MAX)
        if (value === undefined) {
          errors.push({ field: key, message: `${key} 不能超过 ${TEXT_255_MAX} 个字符或含非法字符` })
        }
        break
      default:
        value = undefined
    }
    if (value !== undefined && value !== null) payload[key] = value
  }

  if (errors.length) return { ok: false, payload: null, errors }
  return { ok: true, payload, errors: [] }
}

// ---- Status payload (V25600 single status) ----------------------------------

// buildStatusPayload validates the single-member status write body {status}.
export function buildStatusPayload(status) {
  const value = parseUint(status, STATUS_PENDING, STATUS_BANNED)
  if (value === null || value === undefined) {
    return { ok: false, payload: null, errors: [{ field: 'status', message: '状态只能是 0、1 或 2' }] }
  }
  return { ok: true, payload: { status: value }, errors: [] }
}

// ---- Batch status payload (V25656) ------------------------------------------

// buildBatchStatusPayload validates the batch-status write body {ids, status}.
export function buildBatchStatusPayload(ids, status) {
  const idRes = validateIdList(ids)
  if (!idRes.ok) {
    return { ok: false, payload: null, errors: [{ field: 'ids', message: idRes.message }] }
  }
  const statusRes = buildStatusPayload(status)
  if (!statusRes.ok) return statusRes
  return { ok: true, payload: { ids: idRes.out, status: statusRes.payload.status }, errors: [] }
}

// ---- Groups payload (V25759 assign groups + VIP expiry) ---------------------

// buildGroupsPayload validates the group-assignment form draft and produces the
// PUT body for /admin/users/{id}/groups: {group_ids, primary_group_id?,
// vip_end_at?}. group_ids fully replaces the mapping (an empty array clears
// it); the guest group (id=1) is rejected client-side (the server also raises
// user_group_invalid); primary_group_id must be one of group_ids; vip_end_at is
// tri-state:
//   - clearVipEnd === true          → vip_end_at: null   (清空)
//   - vipEndAt non-empty string     → vip_end_at: <trim>
//   - otherwise                     → key omitted        (保持原值)
// The paid-group + future vip_end_at boundary (id>2 needs an effective
// vip_end_at strictly in the future, else 422 user_vip_end_at_must_future) is
// the SERVER's rule — the effective value depends on the stored vip_end_at
// which this builder intentionally does not re-derive. The page shows the
// server's 422 as the positive example.
export function buildGroupsPayload(draft = {}) {
  const errors = []
  const payload = {}

  const keys = Object.keys(draft)
  for (const key of keys) {
    if (!GROUPS_KEYS.includes(key) && key !== 'clearVipEnd') {
      errors.push({ field: key, message: `未知分配字段: ${key}` })
    }
  }

  if (!Object.prototype.hasOwnProperty.call(draft, 'group_ids')) {
    errors.push({ field: 'group_ids', message: 'group_ids 必填' })
  } else {
    const raw = draft.group_ids
    if (!Array.isArray(raw)) {
      errors.push({ field: 'group_ids', message: 'group_ids 必须是数组' })
    } else {
      const out = []
      const seen = new Set()
      let bad = false
      for (const item of raw) {
        const n = parseUint(item, 1, MAX_GROUP_ID)
        if (n === null || n === undefined) {
          errors.push({ field: 'group_ids', message: `group_ids 元素必须是 1..${MAX_GROUP_ID} 的正整数` })
          bad = true
          break
        }
        if (n === GUEST_GROUP_ID) {
          // v11 assertGroupsExistAndActive rejects the guest group (user_group_invalid);
          // fail fast client-side so the page never sends an invalid assignment.
          errors.push({ field: 'group_ids', message: '游客组(1)禁止分配' })
          bad = true
          break
        }
        if (seen.has(n)) {
          errors.push({ field: 'group_ids', message: 'group_ids 不能有重复项' })
          bad = true
          break
        }
        seen.add(n)
        out.push(n)
      }
      if (!bad) payload.group_ids = out
    }
  }

  if (Object.prototype.hasOwnProperty.call(draft, 'primary_group_id') && draft.primary_group_id != null && draft.primary_group_id !== '') {
    const p = parseUint(draft.primary_group_id, 1, MAX_GROUP_ID)
    if (p === null || p === undefined) {
      errors.push({ field: 'primary_group_id', message: `主组必须是 1..${MAX_GROUP_ID} 的正整数` })
    } else if (!payload.group_ids || !payload.group_ids.includes(p)) {
      errors.push({ field: 'primary_group_id', message: '主组必须是 group_ids 之一' })
    } else {
      payload.primary_group_id = p
    }
  }

  const clearVipEnd = draft.clearVipEnd === true
  const vipEndAtRaw = draft.vip_end_at
  if (clearVipEnd) {
    payload.vip_end_at = null
  } else if (vipEndAtRaw !== null && vipEndAtRaw !== undefined && vipEndAtRaw !== '') {
    if (typeof vipEndAtRaw !== 'string') {
      errors.push({ field: 'vip_end_at', message: 'VIP 到期时间必须是字符串' })
    } else {
      const v = vipEndAtRaw.trim()
      if (v === '') {
        // empty → omit (keep unchanged)
      } else {
        payload.vip_end_at = v
      }
    }
  }

  if (errors.length) return { ok: false, payload: null, errors }
  return { ok: true, payload, errors: [] }
}

// ---- Reset password payload (V25838) ----------------------------------------

// buildResetPasswordPayload validates the reset-password body {new_password}
// against PasswordPolicy (8-72 bytes, at least one letter and one digit).
// The server raises password_too_weak for a weak password; this mirrors it so
// the page can fail fast without a round-trip.
export function buildResetPasswordPayload(draft = {}) {
  const keys = Object.keys(draft)
  const errors = []
  for (const key of keys) {
    if (!PASSWORD_KEYS.includes(key)) {
      errors.push({ field: key, message: `未知字段: ${key}` })
    }
  }
  if (!Object.prototype.hasOwnProperty.call(draft, 'new_password')) {
    errors.push({ field: 'new_password', message: 'new_password 必填' })
  } else if (!isStrongPassword(draft.new_password)) {
    errors.push({
      field: 'new_password',
      message: `密码长度须为 ${PASSWORD_MIN}-${PASSWORD_MAX} 字节，且同时包含字母和数字`
    })
  }
  if (errors.length) return { ok: false, payload: null, errors }
  return { ok: true, payload: { new_password: draft.new_password }, errors: [] }
}

// ---- Delete payload (V25347 batch delete) -----------------------------------

// buildDeletePayload validates the batch-delete body {ids}.
export function buildDeletePayload(ids) {
  const idRes = validateIdList(ids)
  if (!idRes.ok) {
    return { ok: false, payload: null, errors: [{ field: 'ids', message: idRes.message }] }
  }
  return { ok: true, payload: { ids: idRes.out }, errors: [] }
}

// ---- GVA response envelope (management envelope) ----------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  if (status === 404) return 'not_found'
  return `http_${status}`
}

export const PERMISSION_DENIED_MSG = '权限不足'

// parseGvaResponse parses whatever the shared request layer resolves/rejects
// into a normalized result. Success (code===0) → {ok:true, data}; failure →
// {ok:false, code, message, httpStatus}. The machine code lives in data.error;
// Casbin denial arrives as HTTP 200 + code 7 + msg "权限不足" with no machine
// code, which is classified as forbidden (the negative example).
export function parseGvaResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code === 0) {
    return { ok: true, data: envelope.data, httpStatus }
  }
  const machine = readMachineError(envelope.data)
  const message =
    typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message =
      typeof data.msg === 'string' && data.msg ? data.msg : resp.statusText || '请求失败'
    return makeError(machine || statusCode(status), message, status)
  }
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// ---- Detail response parsing -------------------------------------------------

const USER_DETAIL_FIELDS = Object.freeze([
  'id',
  'name',
  'nick_name',
  'qq',
  'email',
  'phone',
  'status',
  'points',
  'points_froze',
  'vip_end_at',
  'pid',
  'pid_2',
  'pid_3',
  'invite_code',
  'invite_count',
  'login_count',
  'login_at',
  'last_login_at',
  'created_at',
  'updated_at',
  'group_ids',
  'primary_group_id',
  'effective_group_ids'
])

// parseDetailData strictly parses the GVA `data` payload of GET /admin/users/
// {id}. `data` must be an object carrying a numeric id; the remaining fields
// are whitelisted (N087 UserDetail DTO). The optional v11 `profile` object is
// ignored (N087 scopes the user_profile read out). portrait/question/answer are
// write-only and therefore absent from this DTO (and from EDITABLE_PROFILE_FIELDS).
export function parseDetailData(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    return makeError('invalid_response', '响应格式不正确', 200)
  }
  const id = Number(data.id)
  if (!Number.isInteger(id) || id < 1) {
    return makeError('invalid_response', '响应格式不正确（缺少 id）', 200)
  }
  const out = {}
  for (const key of USER_DETAIL_FIELDS) {
    if (Object.prototype.hasOwnProperty.call(data, key)) {
      out[key] = data[key]
    }
  }
  out.id = id
  out.group_ids = Array.isArray(data.group_ids) ? data.group_ids : []
  out.effective_group_ids = Array.isArray(data.effective_group_ids)
    ? data.effective_group_ids
    : []
  out.primary_group_id = Number.isInteger(Number(data.primary_group_id))
    ? Number(data.primary_group_id)
    : 0
  return { ok: true, data: out, httpStatus: 200 }
}

// ---- Detail state machine (injectable fetch, testable without Vue) ----------

// createDetailModel drives the loading / empty (no id) / success / error /
// forbidden states of the member detail page. `fetchDetail` is injected: it
// receives the parsed member id and must resolve to the normalized result of
// parseGvaResponse/parseHttpError (or {ok:true, data:<detail>}). `state` may be
// a Vue reactive object.
export function createDetailModel({ fetchDetail, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | empty | success | error | forbidden
      detail: null,
      error: null,
      memberId: null
    }

  const setId = (id) => {
    state.memberId = id
  }

  async function load(id) {
    if (id === null || id === undefined || id === '') {
      state.phase = 'empty'
      state.error = null
      state.detail = null
      state.memberId = null
      return state
    }
    const n = parseUint(id, 1, MAX_USER_ID)
    if (n === null || n === undefined) {
      state.phase = 'error'
      state.error = { code: 'validation_failed', message: '会员ID不合法' }
      state.detail = null
      state.memberId = null
      return state
    }
    state.memberId = n
    state.phase = 'loading'
    state.error = null
    let result
    try {
      result = await fetchDetail(n)
    } catch (err) {
      result = parseHttpError(err)
    }
    if (!result.ok) {
      state.detail = null
      state.error = { code: result.code, message: result.message }
      state.phase =
        result.code === 'forbidden' || result.httpStatus === 403 ? 'forbidden' : 'error'
      return state
    }
    state.detail = result.data
    state.error = null
    state.phase = 'success'
    return state
  }

  return { state, setId, load }
}

// ---- Display helpers ---------------------------------------------------------

export function statusLabel(status) {
  const found = STATUS_OPTIONS.find((s) => s.value === Number(status))
  return found ? found.label : String(status)
}

export function statusTagType(status) {
  const n = Number(status)
  if (n === STATUS_ACTIVE) return 'success'
  if (n === STATUS_BANNED) return 'danger'
  if (n === STATUS_PENDING) return 'warning'
  return 'info'
}

// groupIdsLabel renders a group id list (or '—' when empty).
export function groupIdsLabel(ids) {
  if (!Array.isArray(ids) || ids.length === 0) return '—'
  return ids.join(', ')
}

// vipEndLabel renders vip_end_at, or '未设置' for null/empty.
export function vipEndLabel(v) {
  return v === null || v === undefined || v === '' ? '未设置' : String(v)
}

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}

// parseAffectedCount extracts the affected/deleted count from the action
// responses: {updated} for batch-status (v11 AdminUserService::batchStatus
// returns `['updated' => N]`), {deleted} for batch-delete
// (AdminUserService::batchDelete returns `['deleted' => N]`).
export function parseAffectedCount(data) {
  if (!data || typeof data !== 'object') return null
  if (typeof data.updated === 'number') return data.updated
  if (typeof data.deleted === 'number') return data.deleted
  return null
}

// hasPaidGroup reports whether any group id is a paid group (id>2). Exposed
// for the page to optionally hint the paid-group + vip_end_at boundary before
// submitting (the authoritative 422 still comes from the server).
export function hasPaidGroup(groupIds) {
  if (!Array.isArray(groupIds)) return false
  return groupIds.some((g) => Number(g) > FREE_GROUP_MAX_ID)
}
