// CMS admin cards (卡券) logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of GET/POST/DELETE /admin/cards (v11
// app/admin/controller/Card.php + CardService). List filters sale_status/
// use_status/user_id/wd/time; batch body is {count, money, points, no_charset,
// pwd_charset, format}. Card row: id/no/money/points/use_status/sale_status/
// user_id/used_at/created_at.

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const PAGE_MAX = 1000000000
export const MAX_IDS = 1000
export const BATCH_COUNT_MAX = 1000

// no_charset / pwd_charset enum values (v11 CardService::NO_CHARSETS/PWD_CHARSETS).
export const CHARSETS = Object.freeze(['mixed', 'letter', 'number'])
export const CHARSET_OPTIONS = Object.freeze([
  { value: 'mixed', label: '混合（大写十六进制）' },
  { value: 'letter', label: '纯字母' },
  { value: 'number', label: '纯数字' }
])

// use_status / sale_status: 0/1.
export const USE_STATUS_LABELS = Object.freeze({ 0: '未使用', 1: '已使用' })
export const SALE_STATUS_LABELS = Object.freeze({ 0: '未售出', 1: '已售出' })

export const PERMISSION_DENIED_MSG = '权限不足'

const asString = (v) => (typeof v === 'string' ? v : v === null || v === undefined ? '' : String(v))
const asInt = (v) => {
  const n = Number(v)
  return Number.isFinite(n) ? Math.trunc(n) : 0
}

export function runeCount(s) {
  if (typeof s !== 'string') return 0
  return Array.from(s).length
}

function toPositiveInt(v) {
  if (Number.isInteger(v)) return v > 0 ? v : null
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    if (v !== '0' && v[0] === '0') return null
    const n = Number(v)
    return Number.isSafeInteger(n) && n > 0 ? n : null
  }
  return null
}

function toNonNegativeInt(v) {
  if (v === null || v === undefined || v === '') return null
  if (Number.isInteger(v)) return v >= 0 ? v : undefined
  if (typeof v === 'string' && /^\d+$/.test(v)) {
    const n = Number(v)
    return Number.isSafeInteger(n) && n >= 0 ? n : undefined
  }
  return undefined
}

// buildQuery validates and emits the list filter query.
export function buildQuery({ page = DEFAULT_PAGE, perPage = DEFAULT_PER_PAGE, saleStatus = null, useStatus = null, userId = null, wd = '' } = {}) {
  const errors = []
  const p = toPositiveInt(page)
  if (p === null || p > PAGE_MAX) errors.push({ field: 'page', message: `page 必须是 1 到 ${PAGE_MAX} 的整数` })
  const pp = toPositiveInt(perPage)
  if (pp === null || pp > MAX_PER_PAGE) errors.push({ field: 'per_page', message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 的整数` })

  const query = { page: p, per_page: pp }

  const ss = toNonNegativeInt(saleStatus)
  if (ss === undefined) errors.push({ field: 'sale_status', message: 'sale_status 只能是非负整数' })
  else if (ss !== null) query.sale_status = ss

  const us = toNonNegativeInt(useStatus)
  if (us === undefined) errors.push({ field: 'use_status', message: 'use_status 只能是非负整数' })
  else if (us !== null) query.use_status = us

  const uid = toNonNegativeInt(userId)
  if (uid === undefined) errors.push({ field: 'user_id', message: 'user_id 只能是非负整数' })
  else if (uid !== null) query.user_id = uid

  const w = asString(wd).trim()
  if (w !== '') {
    if (runeCount(w) > 100) errors.push({ field: 'wd', message: 'wd 不能超过 100 个字符' })
    else query.wd = w
  }

  if (errors.length) return { ok: false, query: null, errors }
  return { ok: true, query, errors: [] }
}

// validateBatch validates the batch-create body.
export function validateBatch(input = {}) {
  const errors = []
  const count = toPositiveInt(input.count)
  if (count === null || count > BATCH_COUNT_MAX) errors.push({ field: 'count', message: `count 必须是 1 到 ${BATCH_COUNT_MAX} 的整数` })

  const money = Number(input.money)
  if (!Number.isFinite(money) || money < 0) errors.push({ field: 'money', message: 'money 必须是非负数' })

  const points = toNonNegativeInt(input.points)
  if (points === undefined || points === null) errors.push({ field: 'points', message: 'points 必须是非负整数' })

  const noCharset = asString(input.noCharset) || 'mixed'
  if (!CHARSETS.includes(noCharset)) errors.push({ field: 'no_charset', message: 'no_charset 只能是 mixed/letter/number' })

  const pwdCharset = asString(input.pwdCharset) || 'mixed'
  if (!CHARSETS.includes(pwdCharset)) errors.push({ field: 'pwd_charset', message: 'pwd_charset 只能是 mixed/letter/number' })

  const format = asString(input.format) === 'csv' ? 'csv' : 'json'

  if (errors.length) return { ok: false, body: null, errors }
  return {
    ok: true,
    body: { count, money: String(money), points, no_charset: noCharset, pwd_charset: pwdCharset, format },
    errors: []
  }
}

export function validateDeleteIds(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, ids: [], errors: [{ field: 'ids', message: '请选择要删除的卡券' }] }
  }
  if (ids.length > MAX_IDS) return { ok: false, ids: [], errors: [{ field: 'ids', message: `ids 不能超过 ${MAX_IDS} 条` }] }
  const clean = []
  for (const v of ids) {
    const n = Number(v)
    if (!Number.isSafeInteger(n) || n <= 0) return { ok: false, ids: [], errors: [{ field: 'ids', message: 'ids 必须是正整数' }] }
    clean.push(n)
  }
  return { ok: true, ids: clean, errors: [] }
}

export function useStatusLabel(s) {
  const n = asInt(s)
  return USE_STATUS_LABELS[n] !== undefined ? USE_STATUS_LABELS[n] : '未知'
}

export function saleStatusLabel(s) {
  const n = asInt(s)
  return SALE_STATUS_LABELS[n] !== undefined ? SALE_STATUS_LABELS[n] : '未知'
}

export function normalizeCard(row) {
  if (!row || typeof row !== 'object') return null
  return {
    id: asInt(row.id),
    no: asString(row.no),
    money: asString(row.money),
    points: asInt(row.points),
    useStatus: asInt(row.use_status),
    useStatusLabel: useStatusLabel(row.use_status),
    saleStatus: asInt(row.sale_status),
    saleStatusLabel: saleStatusLabel(row.sale_status),
    userId: asInt(row.user_id),
    usedAt: row.used_at === null || row.used_at === undefined || row.used_at === '' ? '' : asString(row.used_at),
    createdAt: row.created_at === null || row.created_at === undefined ? '' : asString(row.created_at)
  }
}

function unwrapBody(resp) {
  if (!resp || typeof resp !== 'object') return resp
  if ('data' in resp && (resp.headers !== undefined || resp.config !== undefined)) return resp.data
  return resp
}

function makeError(code, message, httpStatus = 200) {
  return { ok: false, code, message, httpStatus }
}

function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string' ? data.error : null
}

export function parseListResponse(resp, httpStatus = 200) {
  const body = unwrapBody(resp)
  const envelope = body && typeof body === 'object' && typeof body.code === 'number' ? body : body
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code !== 0) {
    const machine = readMachineError(envelope.data)
    const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
    return makeError(machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error'), message, httpStatus)
  }
  const data = envelope.data
  if (!data || typeof data !== 'object' || !Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const p = data.pagination || {}
  return {
    ok: true,
    items: data.items.map(normalizeCard).filter((r) => r !== null),
    pagination: {
      page: Number(p.page ?? DEFAULT_PAGE),
      per_page: Number(p.per_page ?? DEFAULT_PER_PAGE),
      total: Number(p.total ?? 0),
      total_pages: Number(p.total_pages ?? 0)
    },
    error: null
  }
}

export function parseMutationResponse(resp, httpStatus = 200) {
  const body = unwrapBody(resp)
  const envelope = body && typeof body === 'object' && typeof body.code === 'number' ? body : body
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code !== 0) {
    const machine = readMachineError(envelope.data)
    const message = typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
    return makeError(machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error'), message, httpStatus)
  }
  return { ok: true, data: envelope.data && typeof envelope.data === 'object' ? envelope.data : {}, error: null }
}

export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) return makeError('network', '网络请求失败', 0)
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message = typeof data.msg === 'string' && data.msg ? data.msg : resp.statusText || '请求失败'
    return makeError(machine || (status === 403 ? 'forbidden' : `http_${status}`), message, status)
  }
  return makeError(status === 403 ? 'forbidden' : `http_${status}`, resp.statusText || '请求失败', status)
}

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}
