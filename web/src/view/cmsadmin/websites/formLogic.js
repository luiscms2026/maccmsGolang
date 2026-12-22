// CMS admin websites create/update form logic (pure, no requests, no Vue, no
// DOM). Mirrors the v11 WebsiteWriteRequest scalar fields (the i18n grid and
// pic_screenshot/classes/tags lists are omitted from the simple form; the
// backend accepts them). The server remains authoritative.

export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 60, required: true },
  type_id: { kind: 'uint', min: 1, required: true },
  sub: { kind: 'string', maxLen: 255 },
  en: { kind: 'string', maxLen: 255 },
  letter: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  area: { kind: 'string', maxLen: 20 },
  lang: { kind: 'string', maxLen: 20 },
  remarks: { kind: 'string', maxLen: 100 },
  tpl: { kind: 'string', maxLen: 30 },
  blurb: { kind: 'string', maxLen: 255 },
  logo: { kind: 'string', maxLen: 255 },
  pic: { kind: 'string', maxLen: 1024 },
  jump_url: { kind: 'url', maxLen: 255 },
  level: { kind: 'uint', min: 0, max: 9 },
  is_locked: { kind: 'uint', min: 0, max: 1 },
  sort: { kind: 'uint', min: 0, max: 2147483647 },
  status: { kind: 'uint', min: 0, max: 1 }
})

export function emptyForm() {
  return {
    type_id: '',
    name: '',
    sub: '',
    en: '',
    letter: '',
    color: '',
    is_locked: 0,
    sort: 0,
    jump_url: '',
    pic: '',
    logo: '',
    area: '',
    lang: '',
    level: 0,
    remarks: '',
    tpl: '',
    blurb: '',
    content: '',
    status: 0,
    tags: []
  }
}

export function fromDetail(detail) {
  const f = emptyForm()
  if (!detail || typeof detail !== 'object') return f
  for (const key of Object.keys(f)) {
    if (!(key in detail)) continue
    const v = detail[key]
    if (key === 'tags') {
      f[key] = Array.isArray(v) ? [...v] : []
    } else if (['type_id', 'is_locked', 'sort', 'level', 'status'].includes(key)) {
      f[key] = v === null || v === undefined ? '' : Number(v)
    } else {
      f[key] = v === null || v === undefined ? '' : String(v)
    }
  }
  return f
}

function countRunes(s) {
  return Array.from(s).length
}

function urlOrEmpty(v) {
  if (v === '') return true
  if (/^https?:\/\/\S+$/.test(v)) return true
  if (v[0] !== '/') return false
  if (v.length >= 2 && (v[1] === '/' || v[1] === '\\')) return false
  return !/\s/.test(v.slice(1))
}

export function validateForm(form, { isCreate = false } = {}) {
  const errors = []
  const push = (field, message) => errors.push({ field, message })

  const name = String(form.name ?? '').trim()
  if (name === '') push('name', '站点名不能为空')
  else if (countRunes(name) > FIELD_LIMITS.name.maxLen) push('name', '站点名超出长度限制')

  if (form.type_id === '' || form.type_id === null || form.type_id === undefined) {
    if (isCreate) push('type_id', '必须选择分类')
  } else if (!Number.isInteger(Number(form.type_id)) || Number(form.type_id) < 1) {
    push('type_id', '分类 ID 必须是正整数')
  }

  for (const key of ['sub', 'en', 'letter', 'color', 'area', 'lang', 'remarks', 'tpl', 'blurb', 'logo', 'pic']) {
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > FIELD_LIMITS[key].maxLen) push(key, `${key} 超出长度限制`)
  }

  for (const key of ['level', 'is_locked', 'sort', 'status']) {
    const v = form[key]
    if (v === '' || v === null || v === undefined) continue
    const n = Number(v)
    const spec = FIELD_LIMITS[key]
    if (!Number.isInteger(n) || n < spec.min || n > spec.max) push(key, `${key} 超出范围`)
  }

  const jump = String(form.jump_url ?? '')
  if (jump !== '' && (countRunes(jump) > FIELD_LIMITS.jump_url.maxLen || !urlOrEmpty(jump))) {
    push('jump_url', '跳转地址不合法')
  }

  return { ok: errors.length === 0, errors }
}

export function buildPayload(form) {
  const payload = {}
  for (const key of ['name', 'sub', 'en', 'letter', 'color', 'jump_url', 'pic', 'logo', 'area', 'lang', 'remarks', 'tpl', 'blurb', 'content']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['level', 'is_locked', 'sort', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  if (form.type_id !== '' && form.type_id !== null && form.type_id !== undefined) {
    payload.type_id = Number(form.type_id)
  }
  payload.tags = Array.isArray(form.tags) ? form.tags.map((t) => String(t).trim()).filter(Boolean) : []
  return payload
}
