import test from 'node:test'
import assert from 'node:assert/strict'

import {
  detailPath,
  updateProfilePath,
  statusPath,
  BATCH_STATUS_PATH,
  groupsPath,
  passwordPath,
  DELETE_PATH,
  STATUS_PENDING,
  STATUS_ACTIVE,
  STATUS_BANNED,
  STATUS_OPTIONS,
  GUEST_GROUP_ID,
  FREE_GROUP_MAX_ID,
  MAX_GROUP_ID,
  NAME_MAX,
  EMAIL_MAX,
  TEXT_255_MAX,
  PASSWORD_MIN,
  PASSWORD_MAX,
  MAX_BATCH_IDS,
  MAX_USER_ID,
  PROFILE_KEYS,
  EDITABLE_PROFILE_FIELDS,
  GROUPS_KEYS,
  PASSWORD_KEYS,
  STATUS_KEYS,
  hasDisallowedChar,
  parseStrictUint,
  parseUint,
  parseName,
  parseDigits,
  parseEmail,
  isStrongPassword,
  buildProfileDraft,
  buildProfilePayload,
  buildStatusPayload,
  buildBatchStatusPayload,
  buildGroupsPayload,
  buildResetPasswordPayload,
  buildDeletePayload,
  parseGvaResponse,
  parseHttpError,
  parseDetailData,
  createDetailModel,
  statusLabel,
  statusTagType,
  groupIdsLabel,
  vipEndLabel,
  formatErrorTitle,
  parseAffectedCount,
  hasPaidGroup,
  PERMISSION_DENIED_MSG
} from './userManageLogic.js'

// Synthetic only — envelopes mirror the Go server's /admin/users* output
// (GVA {code:0, data, msg} / {code:7, data:{error}, msg}), not any real data.

const gvaOk = (data, msg = '成功') => ({ code: 0, data, msg })
const gvaErr = (error, msg = '失败') => ({ code: 7, data: { error }, msg })

const detail = (overrides = {}) => ({
  id: 1,
  name: 'alice',
  nick_name: 'Alice',
  qq: '10001',
  email: 'alice@example.com',
  phone: '13800000000',
  status: STATUS_ACTIVE,
  points: 1200,
  points_froze: 0,
  vip_end_at: '2027-01-01 00:00:00',
  pid: 0,
  pid_2: 0,
  pid_3: 0,
  invite_code: 'A1B2C3',
  invite_count: 3,
  login_count: 7,
  login_at: '2026-12-01 10:00:00',
  last_login_at: '2026-11-30 10:00:00',
  created_at: '2026-06-01 10:00:00',
  updated_at: '2026-12-01 10:00:00',
  group_ids: [2],
  primary_group_id: 2,
  effective_group_ids: [2],
  ...overrides
})

// ---- endpoint paths --------------------------------------------------------

test('endpoint paths match the routediff inventory', () => {
  assert.equal(detailPath(7), '/admin/users/7')
  assert.equal(updateProfilePath(7), '/admin/users/7')
  assert.equal(statusPath(7), '/admin/users/7/status')
  assert.equal(BATCH_STATUS_PATH, '/admin/users/batch-status')
  assert.equal(groupsPath(7), '/admin/users/7/groups')
  assert.equal(passwordPath(7), '/admin/users/7/password')
  assert.equal(DELETE_PATH, '/admin/users')
})

test('key whitelists match v11 AdminUserService', () => {
  assert.deepEqual(PROFILE_KEYS, ['name', 'nick_name', 'qq', 'email', 'phone', 'portrait', 'question', 'answer'])
  assert.deepEqual(EDITABLE_PROFILE_FIELDS, ['name', 'nick_name', 'qq', 'email', 'phone'])
  assert.deepEqual(GROUPS_KEYS, ['group_ids', 'primary_group_id', 'vip_end_at'])
  assert.deepEqual(PASSWORD_KEYS, ['new_password'])
  assert.deepEqual(STATUS_KEYS, ['status'])
})

// ---- primitive parsers ------------------------------------------------------

test('hasDisallowedChar rejects controls/DEL/format chars and allows ZWNJ/ZWJ/SHY', () => {
  assert.equal(hasDisallowedChar('a\u0000b'), true)
  assert.equal(hasDisallowedChar('a\u007Fb'), true)
  assert.equal(hasDisallowedChar('a\u2028b'), true)
  assert.equal(hasDisallowedChar('a\u202Eb'), true) // RLO
  assert.equal(hasDisallowedChar('a\u200Bb'), true) // ZWSP
  assert.equal(hasDisallowedChar('a\u200Db'), false) // ZWJ allowed
  assert.equal(hasDisallowedChar('a\u200Cb'), false) // ZWNJ allowed
  assert.equal(hasDisallowedChar('plain'), false)
})

test('parseStrictUint / parseUint mirror strict-integer semantics', () => {
  assert.equal(parseStrictUint('0'), 0)
  assert.equal(parseStrictUint('01'), undefined) // leading zero rejected
  assert.equal(parseStrictUint(''), null)
  assert.equal(parseStrictUint('x'), undefined)
  assert.equal(parseUint(1, 1, MAX_GROUP_ID), 1)
  assert.equal(parseUint(0, 1, MAX_GROUP_ID), undefined)
  assert.equal(parseUint(65536, 1, MAX_GROUP_ID), undefined)
})

test('parseName mirrors assertGuardedName (non-empty, <=30 runes, no format chars)', () => {
  assert.equal(parseName('alice'), 'alice')
  assert.equal(parseName('  alice  '), 'alice')
  assert.equal(parseName(null), null) // not submitted
  assert.equal(parseName(''), undefined) // empty name is invalid (required)
  assert.equal(parseName('   '), undefined) // blank → invalid
  assert.equal(parseName('a'.repeat(31)), undefined)
  assert.equal(parseName('a\u200Bb'), undefined) // format char
})

test('parseDigits mirrors QQ/phone patterns', () => {
  assert.equal(parseDigits('12345', 5, 15), '12345')
  assert.equal(parseDigits('12345', 5, 20), '12345')
  assert.equal(parseDigits('1234', 5, 15), undefined)
  assert.equal(parseDigits('12a45', 5, 15), undefined)
  assert.equal(parseDigits('', 5, 15), '') // empty clears
})

test('parseEmail mirrors assertEmail', () => {
  assert.equal(parseEmail('a@b.com'), 'a@b.com')
  assert.equal(parseEmail(''), '')
  assert.equal(parseEmail('not-an-email'), undefined)
  assert.equal(parseEmail('a@'), undefined)
})

test('isStrongPassword mirrors PasswordPolicy', () => {
  assert.equal(isStrongPassword('abcd1234'), true)
  assert.equal(isStrongPassword('a1b2c3d4'), true)
  assert.equal(isStrongPassword('abcdefgh'), false) // no digit
  assert.equal(isStrongPassword('12345678'), false) // no letter
  assert.equal(isStrongPassword('a1'), false) // too short
  assert.equal(isStrongPassword('a1' + 'x'.repeat(71)), false) // >72 bytes
})

// ---- profile payload (V25551) ------------------------------------------------

test('buildProfileDraft only exposes the detail fields (P1 regression guard)', () => {
  // The detail DTO never returns portrait/question/answer; even if it did
  // (defensively), the draft must never include the write-only fields.
  const d = detail({ portrait: 'https://x/a.png', question: 'q', answer: 'a' })
  const draft = buildProfileDraft(d)
  assert.deepEqual(Object.keys(draft).sort(), ['email', 'name', 'nick_name', 'phone', 'qq'])
  assert.equal('portrait' in draft, false)
  assert.equal('question' in draft, false)
  assert.equal('answer' in draft, false)
})

test('buildProfileDraft defaults absent editable fields to empty strings', () => {
  const draft = buildProfileDraft({ id: 9, name: 'bob' })
  assert.deepEqual(draft, {
    name: 'bob',
    nick_name: '',
    qq: '',
    email: '',
    phone: ''
  })
})

test('detail → draft → payload never clears write-only portrait/question/answer', () => {
  // Full-chain regression: a detail DTO that has no portrait/question/answer
  // (the real N087 shape) must produce an edit payload that does not touch them.
  const draft = buildProfileDraft(detail())
  const built = buildProfilePayload(draft)
  assert.equal(built.ok, true)
  assert.deepEqual(Object.keys(built.payload).sort(), ['email', 'name', 'nick_name', 'phone', 'qq'])
  assert.equal('portrait' in built.payload, false)
  assert.equal('question' in built.payload, false)
  assert.equal('answer' in built.payload, false)
})

test('buildProfilePayload submits only submitted fields and trims values', () => {
  assert.deepEqual(buildProfilePayload({ name: ' bob ', nick_name: '  Bob  ' }), {
    ok: true,
    payload: { name: 'bob', nick_name: 'Bob' },
    errors: []
  })
})

test('buildProfilePayload rejects unknown keys (server would 422)', () => {
  const res = buildProfilePayload({ status: 1 })
  assert.equal(res.ok, false)
  assert.equal(res.errors[0].field, 'status')
})

test('buildProfilePayload rejects bad name/qq/phone/email', () => {
  assert.equal(buildProfilePayload({ name: '' }).ok, false)
  assert.equal(buildProfilePayload({ qq: '12a' }).ok, false)
  assert.equal(buildProfilePayload({ phone: '123' }).ok, false)
  assert.equal(buildProfilePayload({ email: 'x' }).ok, false)
})

test('buildProfilePayload clears optional fields with empty strings (v11 assert* return \'\')', () => {
  const res = buildProfilePayload({ name: 'alice', qq: '', email: '' })
  assert.equal(res.ok, true)
  assert.deepEqual(res.payload, { name: 'alice', qq: '', email: '' })
})

test('buildProfilePayload omits absent/null fields (partial update)', () => {
  const res = buildProfilePayload({ name: 'alice', qq: null, email: undefined })
  assert.equal(res.ok, true)
  assert.deepEqual(res.payload, { name: 'alice' })
})

// ---- status payload (V25600) -------------------------------------------------

test('buildStatusPayload accepts 0/1/2 and rejects others', () => {
  assert.deepEqual(buildStatusPayload(1), { ok: true, payload: { status: 1 }, errors: [] })
  assert.deepEqual(buildStatusPayload('2'), { ok: true, payload: { status: 2 }, errors: [] })
  assert.equal(buildStatusPayload(3).ok, false)
  assert.equal(buildStatusPayload('').ok, false)
})

// ---- batch status payload (V25656) ------------------------------------------

test('buildBatchStatusPayload validates ids and status together', () => {
  assert.deepEqual(buildBatchStatusPayload([1, 2], 2), {
    ok: true,
    payload: { ids: [1, 2], status: 2 },
    errors: []
  })
  assert.equal(buildBatchStatusPayload([], 1).ok, false)
  assert.equal(buildBatchStatusPayload([0], 1).ok, false)
  assert.equal(buildBatchStatusPayload([1], 3).ok, false)
})

test('buildBatchStatusPayload enforces the 1000-id cap', () => {
  const ids = Array.from({ length: MAX_BATCH_IDS + 1 }, (_, i) => i + 1)
  assert.equal(buildBatchStatusPayload(ids, 1).ok, false)
})

// ---- groups payload (V25759) -------------------------------------------------

test('buildGroupsPayload requires group_ids and validates its elements', () => {
  assert.equal(buildGroupsPayload({}).ok, false)
  assert.equal(buildGroupsPayload({ group_ids: 'x' }).ok, false)
  assert.equal(buildGroupsPayload({ group_ids: [0] }).ok, false)
  assert.equal(buildGroupsPayload({ group_ids: [2, 2] }).ok, false)
  assert.deepEqual(buildGroupsPayload({ group_ids: [2, 3] }), {
    ok: true,
    payload: { group_ids: [2, 3] },
    errors: []
  })
})

test('buildGroupsPayload rejects the guest group (id=1) client-side (P2 guard)', () => {
  const res = buildGroupsPayload({ group_ids: [1] })
  assert.equal(res.ok, false)
  assert.equal(res.errors[0].field, 'group_ids')
  assert.match(res.errors[0].message, /游客组/)
  assert.equal(buildGroupsPayload({ group_ids: [2, 1, 3] }).ok, false)
})

test('buildGroupsPayload accepts an empty group_ids (clears the mapping)', () => {
  assert.deepEqual(buildGroupsPayload({ group_ids: [] }), {
    ok: true,
    payload: { group_ids: [] },
    errors: []
  })
})

test('buildGroupsPayload validates primary_group_id membership', () => {
  assert.equal(buildGroupsPayload({ group_ids: [2], primary_group_id: 3 }).ok, false)
  assert.deepEqual(buildGroupsPayload({ group_ids: [2, 3], primary_group_id: 3 }), {
    ok: true,
    payload: { group_ids: [2, 3], primary_group_id: 3 },
    errors: []
  })
})

test('buildGroupsPayload handles the vip_end_at tri-state (omit / value / null)', () => {
  // omitted when empty
  assert.deepEqual(buildGroupsPayload({ group_ids: [2], vip_end_at: '' }), {
    ok: true,
    payload: { group_ids: [2] },
    errors: []
  })
  // forwarded when provided
  assert.deepEqual(buildGroupsPayload({ group_ids: [2], vip_end_at: ' 2027-01-01 00:00:00 ' }), {
    ok: true,
    payload: { group_ids: [2], vip_end_at: '2027-01-01 00:00:00' },
    errors: []
  })
  // null when clearing
  assert.deepEqual(buildGroupsPayload({ group_ids: [2], clearVipEnd: true }), {
    ok: true,
    payload: { group_ids: [2], vip_end_at: null },
    errors: []
  })
})

test('buildGroupsPayload rejects unknown keys', () => {
  assert.equal(buildGroupsPayload({ group_ids: [2], points: 1 }).ok, false)
})

// ---- reset password payload (V25838) ----------------------------------------

test('buildResetPasswordPayload requires a strong new_password', () => {
  assert.deepEqual(buildResetPasswordPayload({ new_password: 'abcd1234' }), {
    ok: true,
    payload: { new_password: 'abcd1234' },
    errors: []
  })
  assert.equal(buildResetPasswordPayload({}).ok, false)
  assert.equal(buildResetPasswordPayload({ new_password: 'short1' }).ok, false)
  assert.equal(buildResetPasswordPayload({ new_password: 'abcdefgh' }).ok, false)
  assert.equal(buildResetPasswordPayload({ new_password: 'a1', hacker: 1 }).ok, false)
})

// ---- delete payload (V25347) -------------------------------------------------

test('buildDeletePayload validates ids', () => {
  assert.deepEqual(buildDeletePayload([1, 2]), { ok: true, payload: { ids: [1, 2] }, errors: [] })
  assert.equal(buildDeletePayload([]).ok, false)
  assert.equal(buildDeletePayload([0]).ok, false)
})

// ---- GVA envelope parsing ----------------------------------------------------

test('parseGvaResponse maps success and code-7 business failures', () => {
  const ok = parseGvaResponse(gvaOk({ id: 1 }))
  assert.equal(ok.ok, true)
  assert.equal(ok.data.id, 1)

  const err = parseGvaResponse(gvaErr('not_found', '会员不存在'))
  assert.deepEqual(err, { ok: false, code: 'not_found', message: '会员不存在', httpStatus: 200 })
})

test('parseGvaResponse classifies the Casbin denial message as forbidden (反例)', () => {
  const out = parseGvaResponse({ code: 7, data: {}, msg: PERMISSION_DENIED_MSG })
  assert.equal(out.ok, false)
  assert.equal(out.code, 'forbidden')
})

test('parseHttpError maps 401/403/404/422 and network failures', () => {
  assert.equal(parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '无权限' } } }).code, 'forbidden')
  assert.equal(parseHttpError({ response: { status: 401, data: { code: 7, data: null, msg: '未授权' } } }).code, 'unauthorized')
  assert.equal(parseHttpError({ response: { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '会员不存在' } } }).code, 'not_found')
  assert.equal(parseHttpError({ message: 'network' }).code, 'network')
})

test('positive example: paid group without future vip_end_at surfaces 422 user_vip_end_at_must_future', () => {
  // The SERVER is authoritative for the paid-group + future vip boundary; the
  // frontend must surface its 422 machine code verbatim (not a generic error).
  const out = parseHttpError({
    response: {
      status: 422,
      data: { code: 7, data: { error: 'user_vip_end_at_must_future' }, msg: '包时截止时间必须晚于当前时间' }
    }
  })
  assert.deepEqual(out, {
    ok: false,
    code: 'user_vip_end_at_must_future',
    message: '包时截止时间必须晚于当前时间',
    httpStatus: 422
  })
})

// ---- detail parsing ----------------------------------------------------------

test('parseDetailData whitelists the N087 UserDetail DTO and requires an id', () => {
  const out = parseDetailData(detail())
  assert.equal(out.ok, true)
  assert.equal(out.data.id, 1)
  assert.equal(out.data.name, 'alice')
  assert.deepEqual(out.data.group_ids, [2])
  assert.deepEqual(out.data.effective_group_ids, [2])
  assert.equal(out.data.primary_group_id, 2)
})

test('parseDetailData is strict: non-object / missing id are invalid', () => {
  assert.equal(parseDetailData(null).ok, false)
  assert.equal(parseDetailData([]).ok, false)
  assert.equal(parseDetailData({ name: 'alice' }).ok, false) // no id
})

test('parseDetailData ignores the v11 profile object (N087 scopes it out)', () => {
  const out = parseDetailData(detail({ profile: { prefer_types: [] } }))
  assert.equal(out.ok, true)
  assert.equal('profile' in out.data, false)
})

test('parseDetailData never exposes write-only portrait/question/answer', () => {
  const out = parseDetailData(detail({ portrait: 'x', question: 'q', answer: 'a' }))
  assert.equal(out.ok, true)
  assert.equal('portrait' in out.data, false)
  assert.equal('question' in out.data, false)
  assert.equal('answer' in out.data, false)
})

// ---- detail state machine ----------------------------------------------------

test('createDetailModel drives loading → success', async () => {
  const state = {}
  const model = createDetailModel({
    state,
    fetchDetail: async (id) => parseDetailData(detail({ id }))
  })
  const p = model.load(7)
  assert.equal(state.phase, 'loading')
  await p
  assert.equal(state.phase, 'success')
  assert.equal(state.detail.id, 7)
  assert.equal(state.memberId, 7)
})

test('createDetailModel surfaces empty when no id is given', async () => {
  const state = {}
  const model = createDetailModel({ state, fetchDetail: async () => parseDetailData(detail()) })
  await model.load(null)
  assert.equal(state.phase, 'empty')
})

test('createDetailModel surfaces error on an invalid id without fetching', async () => {
  const state = {}
  let called = false
  const model = createDetailModel({
    state,
    fetchDetail: async () => {
      called = true
      return parseDetailData(detail())
    }
  })
  await model.load('abc')
  assert.equal(state.phase, 'error')
  assert.equal(state.error.code, 'validation_failed')
  assert.equal(called, false)
})

test('createDetailModel surfaces forbidden on a 403 rejection (反例)', async () => {
  const state = {}
  const model = createDetailModel({
    state,
    fetchDetail: async () => parseHttpError({ response: { status: 403, data: { code: 7, data: { error: 'forbidden' }, msg: '权限不足' } } })
  })
  await model.load(1)
  assert.equal(state.phase, 'forbidden')
  assert.equal(state.error.code, 'forbidden')
})

test('createDetailModel surfaces error on not_found', async () => {
  const state = {}
  const model = createDetailModel({
    state,
    fetchDetail: async () => parseHttpError({ response: { status: 404, data: { code: 7, data: { error: 'not_found' }, msg: '会员不存在' } } })
  })
  await model.load(999)
  assert.equal(state.phase, 'error')
  assert.equal(state.error.code, 'not_found')
})

// ---- display helpers ----------------------------------------------------------

test('statusLabel / statusTagType map the three states', () => {
  assert.equal(statusLabel(STATUS_PENDING), '待激活')
  assert.equal(statusLabel(STATUS_ACTIVE), '正常')
  assert.equal(statusLabel(STATUS_BANNED), '封禁')
  assert.equal(statusLabel(9), '9')
  assert.equal(statusTagType(STATUS_ACTIVE), 'success')
  assert.equal(statusTagType(STATUS_BANNED), 'danger')
  assert.equal(statusTagType(STATUS_PENDING), 'warning')
})

test('groupIdsLabel / vipEndLabel render empty defaults', () => {
  assert.equal(groupIdsLabel([]), '—')
  assert.equal(groupIdsLabel([2, 3]), '2, 3')
  assert.equal(vipEndLabel(null), '未设置')
  assert.equal(vipEndLabel('2027-01-01 00:00:00'), '2027-01-01 00:00:00')
})

test('formatErrorTitle falls back to a default', () => {
  assert.equal(formatErrorTitle({ code: 'forbidden', message: '权限不足' }), '权限不足')
  assert.equal(formatErrorTitle(null), '加载失败')
})

test('parseAffectedCount extracts updated/deleted', () => {
  assert.equal(parseAffectedCount({ updated: 3 }), 3)
  assert.equal(parseAffectedCount({ deleted: 2 }), 2)
  assert.equal(parseAffectedCount({}), null)
  assert.equal(parseAffectedCount(null), null)
})

test('hasPaidGroup reports paid group presence (id>2)', () => {
  assert.equal(hasPaidGroup([2]), false)
  assert.equal(hasPaidGroup([2, 3]), true)
  assert.equal(hasPaidGroup([]), false)
  assert.equal(hasPaidGroup(null), false)
})

test('constants are consistent with the domain spec', () => {
  assert.equal(GUEST_GROUP_ID, 1)
  assert.equal(FREE_GROUP_MAX_ID, 2)
  assert.equal(MAX_GROUP_ID, 65535)
  assert.equal(NAME_MAX, 30)
  assert.equal(EMAIL_MAX, 120)
  assert.equal(TEXT_255_MAX, 255)
  assert.equal(PASSWORD_MIN, 8)
  assert.equal(PASSWORD_MAX, 72)
  assert.equal(MAX_BATCH_IDS, 1000)
  assert.equal(MAX_USER_ID, 4294967295)
  assert.equal(STATUS_OPTIONS.length, 3)
})
