// CMS admin roles create/update form logic (pure, no requests, no Vue, no DOM).
// Mirrors the v11 RoleWriteRequest scalar fields (the i18n grid is omitted from
// the simple form; the backend accepts it). The server remains authoritative.

export const FIELD_LIMITS = Object.freeze({
  name: { kind: 'string', maxLen: 255, required: true },
  vod_id: { kind: 'uint', min: 1, required: true },
  actor_name: { kind: 'string', maxLen: 255 },
  en: { kind: 'string', maxLen: 255 },
  letter: { kind: 'string', maxLen: 1 },
  color: { kind: 'string', maxLen: 6 },
  remarks: { kind: 'string', maxLen: 100 },
  pic: { kind: 'string', maxLen: 1024 },
  sort: { kind: 'uint', min: 0, max: 65535 },
  level: { kind: 'uint', min: 0, max: 9 },
  is_locked: { kind: 'uint', min: 0, max: 1 },
  status: { kind: 'uint', min: 0, max: 1 },
  tpl: { kind: 'string', maxLen: 30 },
  jump_url: { kind: 'url', maxLen: 150 }
})

export function emptyForm() {
  return {
    vod_id: '',
    actor_id: '',
    actor_name: '',
    name: '',
    en: '',
    letter: '',
    color: '',
    remarks: '',
    pic: '',
    sort: 0,
    level: 0,
    is_locked: 0,
    status: 0,
    tpl: '',
    jump_url: '',
    content: '',
    made_at: ''
  }
}

export function fromDetail(detail) {
  const f = emptyForm()
  if (!detail || typeof detail !== 'object') return f
  for (const key of Object.keys(f)) {
    if (!(key in detail)) continue
    const v = detail[key]
    if (key === 'made_at' && (v === null || v === undefined)) {
      f[key] = ''
    } else if (['vod_id', 'actor_id', 'sort', 'level', 'is_locked', 'status'].includes(key)) {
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
  if (name === '') push('name', '角色名不能为空')
  else if (countRunes(name) > FIELD_LIMITS.name.maxLen) push('name', '角色名超出长度限制')

  if (form.vod_id === '' || form.vod_id === null || form.vod_id === undefined) {
    if (isCreate) push('vod_id', '必须选择所属影片')
  } else if (!Number.isInteger(Number(form.vod_id)) || Number(form.vod_id) < 1) {
    push('vod_id', '影片 ID 必须是正整数')
  }

  for (const key of ['actor_name', 'en', 'letter', 'color', 'remarks', 'pic', 'tpl']) {
    const v = String(form[key] ?? '').trim()
    if (v === '') continue
    if (countRunes(v) > FIELD_LIMITS[key].maxLen) push(key, `${key} 超出长度限制`)
  }

  for (const key of ['sort', 'level', 'is_locked', 'status']) {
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
  for (const key of ['actor_name', 'name', 'en', 'letter', 'color', 'remarks', 'pic', 'tpl', 'jump_url', 'content']) {
    payload[key] = String(form[key] ?? '').trim()
  }
  for (const key of ['sort', 'level', 'is_locked', 'status']) {
    const v = form[key]
    payload[key] = v === '' || v === null || v === undefined ? 0 : Number(v)
  }
  if (form.vod_id !== '' && form.vod_id !== null && form.vod_id !== undefined) {
    payload.vod_id = Number(form.vod_id)
  }
  if (form.actor_id !== '' && form.actor_id !== null && form.actor_id !== undefined) {
    payload.actor_id = Number(form.actor_id)
  }
  const madeAt = String(form.made_at ?? '')
  if (madeAt !== '') {
    payload.made_at = madeAt.replace('T', ' ').slice(0, 19)
  }
  return payload
}
