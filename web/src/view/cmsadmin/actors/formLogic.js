// CMS admin actors create/update form logic (pure, no requests, no Vue, no
// DOM). It mirrors the v11 ActorWriteRequest scalar fields
// (docs/contracts/openapi.yaml + app/common/service/ActorService.php STRING_FIELDS
// / UINT_FIELDS / URL_OR_EMPTY / mergeContent / mergeNullableDatetime) minus the
// cross-service keys the actor slice does not accept (tags/classes/i18n/uptag).
//
// Responsibilities:
//   1. emptyForm()        — the blank create form (typed defaults).
//   2. fromDetail(detail) — populate the form from a detail payload.
//   3. validateForm()     — mirror the server-side field rules client-side
//                           (the server stays authoritative).
//   4. buildPayload()     — assemble the POST/PUT body: every scalar field is
//                           submitted, `made_at` is omitted when empty (keep on
//                           update / null on create), and `type_id` is omitted
//                           when empty on update (keep the current value).
//
// Everything is pure data and injectable so it can be tested without a network
// or a real store. No actor data is fabricated.

// Column widths / ranges (ActorService). `CONTENT_MAX_BYTES` is byte length
// (actor.content is TEXT, 65535 bytes), unlike the rune-counted string fields.
export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 255, required: true },
  type_id: { kind: 'uint', min: 1, required: true },
  en: { kind: 'string', maxLen: 255 },
  alias: { kind: 'string', maxLen: 255 },
  sex: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  pic: { kind: 'string', maxLen: 1024 },
  blurb: { kind: 'string', maxLen: 255 },
  remarks: { kind: 'string', maxLen: 100 },
  area: { kind: 'string', maxLen: 20 },
  height: { kind: 'string', maxLen: 10 },
  weight: { kind: 'string', maxLen: 10 },
  birthday: { kind: 'string', maxLen: 10 },
  birth_area: { kind: 'string', maxLen: 20 },
  blood: { kind: 'string', maxLen: 10 },
  starsign: { kind: 'string', maxLen: 10 },
  school: { kind: 'string', maxLen: 20 },
  works: { kind: 'string', maxLen: 255 },
  level: { kind: 'uint', min: 0, max: 9 },
  is_locked: { kind: 'uint', min: 0, max: 1 },
  letter: { kind: 'string', maxLen: 1 },
  tpl: { kind: 'string', maxLen: 30 },
  jump_url: { kind: 'url', maxLen: 150 },
  content: { kind: 'content', maxBytes: 65535 },
  made_at: { kind: 'datetime' },
  status: { kind: 'uint', min: 0, max: 1 }
})

// The order the fields are rendered in the form (grouped roughly by v11).
export const FORM_FIELD_ORDER = Object.freeze([
  'type_id', 'name', 'en', 'alias', 'letter', 'sex', 'color', 'pic', 'level',
  'is_locked', 'status', 'blurb', 'remarks', 'area', 'height', 'weight',
  'birthday', 'birth_area', 'blood', 'starsign', 'school', 'works', 'tpl',
  'jump_url', 'content', 'made_at'
])

export function emptyForm() {
  return {
    type_id: '',
    name: '',
    en: '',
    alias: '',
    sex: '',
    color: '',
    pic: '',
    blurb: '',
    remarks: '',
    area: '',
    height: '',
    weight: '',
    birthday: '',
    birth_area: '',
    blood: '',
    starsign: '',
    school: '',
    works: '',
    level: 0,
    is_locked: 0,
    letter: '',
    tpl: '',
    jump_url: '',
    content: '',
    made_at: '',
    status: 0,
    // v11 ActorWriteRequest tags/classes name lists and the actor_i18n map
    // (lang -> {field: value}). tags/classes are comma-edited in the UI and
    // submitted as arrays; i18n is submitted as the lang map.
    tags: [],
    classes: [],
    i18n: {}
  }
}

// fromDetail populates a form from a detail payload (numbers → string/number as
// the form fields expect; nullable made_at → '').
export function fromDetail(detail) {
  const f = emptyForm()
  if (!detail || typeof detail !== 'object') return f
  for (const key of Object.keys(f)) {
    if (!(key in detail)) continue
    const v = detail[key]
    if (key === 'made_at' && (v === null || v === undefined)) {
      f[key] = ''
    } else if (key === 'tags' || key === 'classes') {
      f[key] = Array.isArray(v) ? v.slice() : []
    } else if (key === 'i18n') {
      f[key] = v && typeof v === 'object' && !Array.isArray(v) ? v : {}
    } else if (key === 'level' || key === 'is_locked' || key === 'status' || key === 'type_id') {
      f[key] = v === null || v === undefined ? '' : Number(v)
    } else {
      f[key] = v === null || v === undefined ? '' : String(v)
    }
  }
  return f
}

// countRunes counts Unicode code points (mb_strlen semantics).
function countRunes(s) {
  return Array.from(s).length
}

// countBytes is UTF-8 byte length (strlen semantics for content).
function countBytes(s) {
  return new TextEncoder().encode(s).length
}

// hasDisallowedChar mirrors the v11 FormatCharGuard subset for the client
// pre-check.
const DISALLOWED_FORMAT_RE =
  /[\u2028\u2029\u200B\u200E\u200F\u202A-\u202E\u2060\u2066-\u2069\u061C\uFEFF]/

function hasDisallowedChar(value) {
  if (DISALLOWED_FORMAT_RE.test(value)) return true
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

// urlOrEmpty mirrors v11 URL_OR_EMPTY: empty, http(s)://…, or a root-relative
// path whose second char is not '/' or '\'.
function urlOrEmpty(v) {
  if (v === '') return true
  if (/^https?:\/\/\S+$/.test(v)) return true
  if (v[0] !== '/') return false
  if (v.length >= 2 && (v[1] === '/' || v[1] === '\\')) return false
  return !/\s/.test(v.slice(1))
}

// validateForm validates the whole form against FIELD_LIMITS. `isCreate`
// requires type_id (on update an empty type_id keeps the current value).
export function validateForm(form, { isCreate = false } = {}) {
  const errors = []
  const push = (field, message) => errors.push({ field, message })

  const limits = FIELD_LIMITS

  // name: required, trimmed non-empty.
  const name = String(form.name ?? '').trim()
  if (name === '') {
    push('name', '姓名不能为空')
  } else if (countRunes(name) > limits.name.maxLen || hasDisallowedChar(name)) {
    push('name', `姓名超出限制（最多 ${limits.name.maxLen} 字）`)
  }

  // type_id: required on create; must be a positive integer when present.
  if (form.type_id === '' || form.type_id === null || form.type_id === undefined) {
    if (isCreate) push('type_id', '必须选择分类')
  } else {
    const n = Number(form.type_id)
    if (!Number.isInteger(n) || n < 1) push('type_id', '分类必须是正整数')
  }

  for (const key of ['en', 'alias', 'sex', 'color', 'pic', 'blurb', 'remarks', 'area', 'height', 'weight', 'birthday', 'birth_area', 'blood', 'starsign', 'school', 'works', 'letter', 'tpl']) {
    const spec = limits[key]
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > spec.maxLen || hasDisallowedChar(v)) {
      push(key, `${key} 超出限制（最多 ${spec.maxLen} 字）`)
    }
  }

  for (const key of ['level', 'is_locked', 'status']) {
    const spec = limits[key]
    const v = form[key]
    if (v === '' || v === null || v === undefined) continue
    const n = Number(v)
    if (!Number.isInteger(n) || n < spec.min || n > spec.max) {
      push(key, `${key} 必须在 ${spec.min} 到 ${spec.max} 之间`)
    }
  }

  const jump = String(form.jump_url ?? '')
  if (jump !== '' && (countRunes(jump) > limits.jump_url.maxLen || !urlOrEmpty(jump))) {
    push('jump_url', '跳转地址不合法（空、http(s):// 或站内 / 路径）')
  }

  if (countBytes(String(form.content ?? '')) > limits.content.maxBytes) {
    push('content', `简介正文超出 ${limits.content.maxBytes} 字节`)
  }

  const madeAt = String(form.made_at ?? '')
  if (madeAt !== '' && isNaN(Date.parse(madeAt))) {
    push('made_at', '日期格式不合法')
  }

  return { ok: errors.length === 0, errors }
}

// buildPayload assembles the POST/PUT body from a form. Scalar strings are
// trimmed; int fields are numbers; `made_at` is omitted when empty; `type_id`
// is omitted when empty (the backend keeps the current value on update).
// tags/classes are submitted as arrays of trimmed names; i18n is submitted as
// the lang map verbatim (empty entries are omitted).
export function buildPayload(form, { isCreate = false } = {}) {
  const payload = {}
  for (const key of ['name', 'en', 'alias', 'sex', 'color', 'pic', 'blurb', 'remarks', 'area', 'height', 'weight', 'birthday', 'birth_area', 'blood', 'starsign', 'school', 'works', 'letter', 'tpl', 'jump_url', 'content']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['level', 'is_locked', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  if (form.type_id !== '' && form.type_id !== null && form.type_id !== undefined) {
    payload.type_id = Number(form.type_id)
  }
  const tags = Array.isArray(form.tags) ? form.tags.map((s) => String(s ?? '').trim()).filter((s) => s !== '') : []
  const classes = Array.isArray(form.classes) ? form.classes.map((s) => String(s ?? '').trim()).filter((s) => s !== '') : []
  payload.tags = tags
  payload.classes = classes
  if (form.i18n && typeof form.i18n === 'object' && !Array.isArray(form.i18n) && Object.keys(form.i18n).length > 0) {
    payload.i18n = form.i18n
  }
  const madeAt = String(form.made_at ?? '')
  if (madeAt !== '') {
    payload.made_at = madeAt.replace('T', ' ').slice(0, 19)
  }
  return payload
}
