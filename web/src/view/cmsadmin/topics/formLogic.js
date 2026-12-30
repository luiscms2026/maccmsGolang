// CMS admin topics create/update form logic (pure, no requests, no Vue, no DOM).
// Mirrors the v11 TopicWriteRequest scalar fields (extend/relations/i18n are
// omitted from the simple form; the backend accepts them). The server remains
// authoritative.

export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 255, required: true },
  en: { kind: 'string', maxLen: 255 },
  sub: { kind: 'string', maxLen: 255 },
  letter: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  tpl: { kind: 'string', maxLen: 30 },
  mid_scope: { kind: 'string', maxLen: 255 },
  pic: { kind: 'string', maxLen: 1024 },
  pic_thumb: { kind: 'string', maxLen: 1024 },
  pic_slide: { kind: 'string', maxLen: 1024 },
  seo_key: { kind: 'string', maxLen: 255 },
  seo_des: { kind: 'string', maxLen: 255 },
  seo_title: { kind: 'string', maxLen: 255 },
  blurb: { kind: 'string', maxLen: 255 },
  remarks: { kind: 'string', maxLen: 100 },
  level: { kind: 'uint', min: 0, max: 9 },
  sort: { kind: 'uint', min: 0, max: 65535 },
  status: { kind: 'uint', min: 0, max: 1 }
})

export function emptyForm() {
  return {
    name: '',
    en: '',
    sub: '',
    letter: '',
    color: '',
    tpl: '',
    mid_scope: '',
    pic: '',
    pic_thumb: '',
    pic_slide: '',
    seo_key: '',
    seo_des: '',
    seo_title: '',
    blurb: '',
    remarks: '',
    level: 0,
    sort: 0,
    status: 1,
    content: '',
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
    } else if (['level', 'sort', 'status'].includes(key)) {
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

export function validateForm(form, { isCreate = false } = {}) {
  const errors = []
  const push = (field, message) => errors.push({ field, message })

  const name = String(form.name ?? '').trim()
  if (name === '') push('name', '专题名不能为空')
  else if (countRunes(name) > FIELD_LIMITS.name.maxLen) push('name', '专题名超出长度限制')

  for (const key of ['en', 'sub', 'letter', 'color', 'tpl', 'mid_scope', 'pic', 'pic_thumb', 'pic_slide', 'seo_key', 'seo_des', 'seo_title', 'blurb', 'remarks']) {
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > FIELD_LIMITS[key].maxLen) push(key, `${key} 超出长度限制`)
  }

  for (const key of ['level', 'sort', 'status']) {
    const v = form[key]
    if (v === '' || v === null || v === undefined) continue
    const n = Number(v)
    const spec = FIELD_LIMITS[key]
    if (!Number.isInteger(n) || n < spec.min || n > spec.max) push(key, `${key} 超出范围`)
  }

  return { ok: errors.length === 0, errors }
}

export function buildPayload(form) {
  const payload = {}
  for (const key of ['name', 'en', 'sub', 'letter', 'color', 'tpl', 'mid_scope', 'pic', 'pic_thumb', 'pic_slide', 'seo_key', 'seo_des', 'seo_title', 'blurb', 'remarks', 'content']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['level', 'sort', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  payload.tags = Array.isArray(form.tags) ? form.tags.map((t) => String(t).trim()).filter(Boolean) : []
  return payload
}
