// CMS admin mangas create/update form logic (pure, no requests, no Vue, no
// DOM). Mirrors the v11 MangaWriteRequest scalar fields + chapter_sources (the
// i18n/relations grids are omitted from the simple form; the backend accepts
// them). The server remains authoritative.

export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 255, required: true },
  type_id: { kind: 'uint', min: 1, required: true },
  sub: { kind: 'string', maxLen: 255 },
  en: { kind: 'string', maxLen: 255 },
  letter: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  source_name: { kind: 'string', maxLen: 30 },
  author: { kind: 'string', maxLen: 255 },
  pic: { kind: 'string', maxLen: 1024 },
  blurb: { kind: 'string', maxLen: 255 },
  remarks: { kind: 'string', maxLen: 100 },
  serial: { kind: 'string', maxLen: 20 },
  copyright_info: { kind: 'string', maxLen: 255 },
  level: { kind: 'uint', min: 0, max: 9 },
  is_locked: { kind: 'uint', min: 0, max: 1 },
  points: { kind: 'uint', min: 0, max: 65535 },
  points_detail: { kind: 'uint', min: 0, max: 65535 },
  total: { kind: 'uint', min: 0, max: 16777215 },
  age_rating: { kind: 'uint', min: 0, max: 2 },
  orientation: { kind: 'uint', min: 0, max: 3 },
  is_vip: { kind: 'uint', min: 0, max: 1 },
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
    source_name: '',
    author: '',
    pic: '',
    blurb: '',
    remarks: '',
    serial: '',
    copyright_info: '',
    level: 0,
    is_locked: 0,
    points: 0,
    points_detail: 0,
    total: 0,
    age_rating: 0,
    orientation: 0,
    is_vip: 0,
    status: 0,
    content: '',
    tags: [],
    chapter_sources: [{ sid: '', name: '', chapters: [{ nid: '', name: '', url: '', pages: '' }] }]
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
    } else if (key === 'chapter_sources') {
      f[key] = Array.isArray(v) && v.length ? v.map((src) => ({
        sid: src.sid ?? '',
        name: src.name ?? '',
        chapters: (Array.isArray(src.chapters) && src.chapters.length ? src.chapters : [{ nid: '', name: '', url: '', pages: '' }]).map((ch) => ({
          nid: ch.nid ?? '', name: ch.name ?? '', url: ch.url ?? '', pages: Array.isArray(ch.pages) ? ch.pages.join('\n') : ''
        }))
      })) : [{ sid: '', name: '', chapters: [{ nid: '', name: '', url: '', pages: '' }] }]
    } else if (['type_id', 'level', 'is_locked', 'points', 'points_detail', 'total', 'age_rating', 'orientation', 'is_vip', 'status'].includes(key)) {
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
  if (name === '') push('name', '漫画名不能为空')
  else if (countRunes(name) > FIELD_LIMITS.name.maxLen) push('name', '漫画名超出长度限制')

  if (form.type_id === '' || form.type_id === null || form.type_id === undefined) {
    if (isCreate) push('type_id', '必须选择分类')
  } else if (!Number.isInteger(Number(form.type_id)) || Number(form.type_id) < 1) {
    push('type_id', '分类 ID 必须是正整数')
  }

  for (const key of ['sub', 'en', 'letter', 'color', 'source_name', 'author', 'pic', 'blurb', 'remarks', 'serial', 'copyright_info']) {
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > FIELD_LIMITS[key].maxLen) push(key, `${key} 超出长度限制`)
  }

  for (const key of ['level', 'is_locked', 'points', 'points_detail', 'total', 'age_rating', 'orientation', 'is_vip', 'status']) {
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
  for (const key of ['name', 'sub', 'en', 'letter', 'color', 'source_name', 'author', 'pic', 'blurb', 'remarks', 'serial', 'copyright_info', 'content']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['level', 'is_locked', 'points', 'points_detail', 'total', 'age_rating', 'orientation', 'is_vip', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  if (form.type_id !== '' && form.type_id !== null && form.type_id !== undefined) {
    payload.type_id = Number(form.type_id)
  }
  payload.tags = Array.isArray(form.tags) ? form.tags.map((t) => String(t).trim()).filter(Boolean) : []
  payload.chapter_sources = (Array.isArray(form.chapter_sources) ? form.chapter_sources : [])
    .filter((src) => src && (src.name || src.chapters.some((ch) => ch.name || ch.url)))
    .map((src) => ({
      name: String(src.name ?? '').trim(),
      sid: src.sid === '' || src.sid === null || src.sid === undefined ? undefined : Number(src.sid),
      chapters: (Array.isArray(src.chapters) ? src.chapters : [])
        .filter((ch) => ch && (ch.name || ch.url))
        .map((ch) => ({
          name: String(ch.name ?? '').trim(),
          url: String(ch.url ?? '').trim(),
          nid: ch.nid === '' || ch.nid === null || ch.nid === undefined ? undefined : Number(ch.nid),
          pages: String(ch.pages ?? '').split('\n').map((p) => p.trim()).filter(Boolean)
        }))
    }))
  return payload
}
