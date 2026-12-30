// CMS admin tags create/update/delete form logic (pure, no requests, no Vue,
// no DOM).
//
// Frontend mirror of POST/PUT/DELETE /admin/tags (v11
// app/admin/controller/Tag.php::store/update/destroy + TagWriteValidate +
// DictionaryDeleteValidate). The write body is {name} (required string, raw
// rune count <= 500); the delete body is {ids: int[]} (1..1000 strict positive
// integers <= 4294967295). Error machine codes: validation_failed (422),
// tag_name_duplicate (422), tag_in_use (422), not_found (404).
//
// Everything here is pure and injectable so the interactions can be tested with
// node:test without a network or Element Plus.

export const NAME_MAX = 500
export const MAX_IDS = 1000
export const MAX_TAG_ID = 4294967295

export const PERMISSION_DENIED_MSG = '权限不足'

// runeCount counts Unicode code points (matching Go utf8.RuneCountInString).
export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

// validateName validates a tag name against TagWriteValidate (required string,
// raw rune count <= NAME_MAX). Returns { ok, name, errors }.
export function validateName(name) {
  const errors = []
  const s = typeof name === 'string' ? name : ''
  if (s.trim() === '') {
    errors.push({ field: 'name', message: 'name 不能为空' })
  } else if (runeCount(s) > NAME_MAX) {
    errors.push({ field: 'name', message: `name 长度不能超过 ${NAME_MAX}` })
  }
  if (errors.length) return { ok: false, name: '', errors }
  return { ok: true, name: s, errors: [] }
}

// validateDeleteIds validates the selected tag ids against
// DictionaryDeleteValidate (1..MAX_IDS strict positive integers <= MAX_TAG_ID).
// Returns { ok, ids, errors }.
export function validateDeleteIds(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: '请选择要删除的标签' }] }
  }
  if (ids.length > MAX_IDS) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: `ids 不能超过 ${MAX_IDS} 条` }] }
  }
  const clean = []
  const errors = []
  for (const v of ids) {
    const n = Number(v)
    if (!Number.isSafeInteger(n) || n < 1 || n > MAX_TAG_ID) {
      errors.push({ field: 'ids', message: 'ids 必须是 1..4294967295 的整数' })
      break
    }
    clean.push(n)
  }
  if (errors.length) return { ok: false, ids: [], errors }
  return { ok: true, ids: clean, errors: [] }
}

function unwrapBody(resp) {
  if (!resp || typeof resp !== 'object') return resp
  if ('data' in resp && (resp.headers !== undefined || resp.config !== undefined)) {
    return resp.data
  }
  return resp
}

function makeError(code, message) {
  return { ok: false, data: null, error: { code, message } }
}

// parseMutationResponse normalizes a POST/PUT/DELETE /admin/tags success or
// failure body into { ok, data, error }. Success bodies are either the GVA
// {code:0, data, msg} envelope or the v11 {status:'ok', data, trace_id}
// envelope; failures carry the machine code in data.error (GVA) or error (v11).
export function parseMutationResponse(resp) {
  const body = unwrapBody(resp)
  const obj = body && typeof body === 'object' ? body : {}

  if (typeof obj.code === 'number') {
    if (obj.code !== 0) {
      const code =
        obj.data && typeof obj.data === 'object' && typeof obj.data.error === 'string'
          ? obj.data.error
          : 'internal_error'
      const message =
        (obj.data && typeof obj.data === 'object' && typeof obj.data.error === 'string' &&
          obj.msg)
          ? obj.msg
          : obj.msg || '请求失败'
      return makeError(code, message)
    }
    return { ok: true, data: obj.data && typeof obj.data === 'object' ? obj.data : {}, error: null }
  }

  if (obj.status === 'ok') {
    return { ok: true, data: obj.data && typeof obj.data === 'object' ? obj.data : {}, error: null }
  }

  const code = obj.error ? String(obj.error) : 'invalid_response'
  const message = obj.message || '响应格式错误'
  return makeError(code, message)
}

// classifyMutationError maps an axios rejection for a mutation into a
// classified error. It mirrors listLogic.classifyError but keeps the machine
// code first-class for duplicate/in-use reporting.
export function classifyMutationError(error) {
  const resp = error && error.response
  const httpStatus = resp && typeof resp.status === 'number' ? resp.status : 0
  const body = resp && resp.data ? resp.data : null

  let code = ''
  let message = ''
  if (body && typeof body === 'object') {
    if (typeof body.error === 'string' && body.error) code = body.error
    else if (
      body.data &&
      typeof body.data === 'object' &&
      typeof body.data.error === 'string'
    ) {
      code = body.data.error
    }
    message = String(body.message || body.msg || '')
  }

  if (code === 'tag_name_duplicate') {
    return { code, message: message || '标签名已存在' }
  }
  if (code === 'tag_in_use') {
    return { code, message: message || '标签仍被内容引用，无法删除' }
  }
  if (httpStatus === 401) {
    return { code: code || 'unauthenticated', message: message || '未登录或登录已过期' }
  }
  if (httpStatus === 403) {
    return { code: code || 'forbidden', message: message || '没有操作权限' }
  }
  if (httpStatus === 422) {
    return { code: code || 'validation_failed', message: message || '参数校验失败' }
  }
  if (httpStatus === 404) {
    return { code: code || 'not_found', message: message || '标签不存在' }
  }
  if (httpStatus === 0) {
    return { code: 'network_error', message: (error && error.message) || '网络连接失败' }
  }
  return { code: code || 'unknown_error', message: message || '请求失败' }
}
