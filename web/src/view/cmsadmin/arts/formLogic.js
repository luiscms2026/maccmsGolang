// CMS admin arts create/update form logic (pure, no requests, no Vue, no DOM).
//
// Mirrors the v11 ArtWriteRequest scalar fields plus pages/tags/classes (the
// i18n grid and relations are omitted from the simple form; the backend accepts
// them but the page keeps the common subset). The server remains the
// authoritative validator; this module only pre-checks and assembles the body.
//
// Everything is pure data and injectable so it can be tested without a network
// or a real store. No article data is fabricated.

export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 255, required: true },
  type_id: { kind: 'uint', min: 1, required: true },
  group_id: { kind: 'uint', min: 0 },
  sub: { kind: 'string', maxLen: 255 },
  en: { kind: 'string', maxLen: 255 },
  letter: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  source_name: { kind: 'string', maxLen: 30 },
  author: { kind: 'string', maxLen: 30 },
  pic: { kind: 'string', maxLen: 1024 },
  pic_thumb: { kind: 'string', maxLen: 1024 },
  pic_slide: { kind: 'string', maxLen: 1024 },
  blurb: { kind: 'string', maxLen: 255 },
  remarks: { kind: 'string', maxLen: 100 },
  jump_url: { kind: 'url', maxLen: 150 },
  tpl: { kind: 'string', maxLen: 30 },
  level: { kind: 'uint', min: 0, max: 9 },
  is_locked: { kind: 'uint', min: 0, max: 1 },
  points: { kind: 'uint', min: 0, max: 65535 },
  points_detail: { kind: 'uint', min: 0, max: 65535 },
  status: { kind: 'uint', min: 0, max: 1 },
  pwd: { kind: 'string', maxLen: 10 },
  pwd_url: { kind: 'string', maxLen: 255 }
})

const PAGE_TITLE_MAX = 255
const PAGE_NOTE_MAX = 1000

export function emptyForm() {
  return {
    type_id: '',
    group_id: '',
    name: '',
    sub: '',
    en: '',
    letter: '',
    color: '',
    source_name: '',
    author: '',
    pic: '',
    pic_thumb: '',
    pic_slide: '',
    blurb: '',
    remarks: '',
    jump_url: '',
    tpl: '',
    level: 0,
    is_locked: 0,
    points: 0,
    points_detail: 0,
    status: 0,
    pwd: '',
    pwd_url: '',
    pic_screenshot: '',
    relations: '',
    tags: [],
    classes: [],
    i18n: {},
    pages: [{ title: '', note: '', content: '' }]
  }
}

// fromDetail populates a form from a detail payload (numbers → numbers, strings
// → strings, tags/classes/pages → arrays).
export function fromDetail(detail) {
  const f = emptyForm()
  if (!detail || typeof detail !== 'object') return f
  for (const key of Object.keys(f)) {
    if (!(key in detail)) continue
    const v = detail[key]
    if (key === 'tags' || key === 'classes') {
      f[key] = Array.isArray(v) ? [...v] : []
    } else if (key === 'i18n') {
      f[key] = v && typeof v === 'object' && !Array.isArray(v) ? v : {}
    } else if (key === 'pages') {
      f[key] = Array.isArray(v) && v.length ? v.map((p) => ({ title: p.title || '', note: p.note || '', content: p.content || '' })) : [{ title: '', note: '', content: '' }]
    } else if (key === 'pic_screenshot') {
      f[key] = Array.isArray(v) ? JSON.stringify(v) : ''
    } else if (key === 'relations') {
      f[key] = Array.isArray(v) ? JSON.stringify(v) : ''
    } else if (['level', 'is_locked', 'points', 'points_detail', 'status', 'type_id', 'group_id'].includes(key)) {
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
  if (name === '') push('name', '标题不能为空')
  else if (countRunes(name) > FIELD_LIMITS.name.maxLen) push('name', '标题超出长度限制')

  if (form.type_id === '' || form.type_id === null || form.type_id === undefined) {
    if (isCreate) push('type_id', '必须选择分类')
  } else if (!Number.isInteger(Number(form.type_id)) || Number(form.type_id) < 1) {
    push('type_id', '分类必须是正整数')
  }

  for (const key of ['sub', 'en', 'letter', 'color', 'source_name', 'author', 'pic', 'pic_thumb', 'pic_slide', 'blurb', 'remarks', 'tpl', 'pwd', 'pwd_url']) {
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > FIELD_LIMITS[key].maxLen) push(key, `${key} 超出长度限制`)
  }

  for (const key of ['level', 'is_locked', 'points', 'points_detail', 'status']) {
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

  const pages = Array.isArray(form.pages) ? form.pages : []
  if (pages.length < 1) push('pages', '至少需要一页正文')
  for (const p of pages) {
    if (countRunes(String(p.title ?? '').trim()) > PAGE_TITLE_MAX) push('pages', '分页标题超出长度限制')
    if (countRunes(String(p.note ?? '').trim()) > PAGE_NOTE_MAX) push('pages', '分页备注超出长度限制')
  }

  return { ok: errors.length === 0, errors }
}

// buildPayload assembles the POST/PUT body. tags/classes are joined from the
// input array (the form stores them as a comma-separated string in some UIs; here
// they stay arrays). pages are emitted as {title, note, content}.
export function buildPayload(form) {
  const payload = {}
  for (const key of ['name', 'sub', 'en', 'letter', 'color', 'source_name', 'author', 'pic', 'pic_thumb', 'pic_slide', 'blurb', 'remarks', 'jump_url', 'tpl', 'pwd', 'pwd_url']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['level', 'is_locked', 'points', 'points_detail', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  if (form.type_id !== '' && form.type_id !== null && form.type_id !== undefined) {
    payload.type_id = Number(form.type_id)
  }
  if (form.group_id !== '' && form.group_id !== null && form.group_id !== undefined) {
    payload.group_id = Number(form.group_id)
  }
  if (typeof form.pic_screenshot === 'string' && form.pic_screenshot.trim() !== '') {
    try {
      const arr = JSON.parse(form.pic_screenshot)
      if (Array.isArray(arr)) payload.pic_screenshot = arr
    } catch {
      // leave unset on malformed JSON; server rejects missing/invalid
    }
  }
  if (typeof form.relations === 'string' && form.relations.trim() !== '') {
    try {
      const arr = JSON.parse(form.relations)
      if (Array.isArray(arr)) payload.relations = arr
    } catch {
      // leave unset on malformed JSON; server rejects missing/invalid
    }
  }
  payload.tags = Array.isArray(form.tags) ? form.tags.map((t) => String(t).trim()).filter(Boolean) : []
  payload.classes = Array.isArray(form.classes) ? form.classes.map((c) => String(c).trim()).filter(Boolean) : []
  payload.pages = (Array.isArray(form.pages) ? form.pages : []).map((p) => ({
    title: String(p.title ?? '').trim(),
    note: String(p.note ?? '').trim(),
    content: String(p.content ?? '')
  }))
  if (form.i18n && typeof form.i18n === 'object' && !Array.isArray(form.i18n) && Object.keys(form.i18n).length > 0) {
    payload.i18n = form.i18n
  }
  return payload
}
