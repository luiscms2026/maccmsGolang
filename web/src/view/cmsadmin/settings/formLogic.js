// CMS admin settings form logic (pure, no requests, no Vue, no DOM).
//
// This module is the frontend mirror of server/service/cmsadmin/settings:
// whitelist + partial update + secret masking with "mask/empty write never
// overwrites the stored value". Everything is injectable — the field schema and
// the draft values are plain data — so the form can be driven and tested
// without touching the network or a real store.

// Fixed placeholder returned for non-empty secret fields. Constant length so it
// never leaks the original value length.
export const SECRET_MASK = '********'

// Field type constants, kept in sync with the config schema type names.
export const FIELD_TYPE = Object.freeze({
  STRING: 'string',
  MULTILINE: 'multiline_string',
  URL: 'url',
  ENUM: 'enum',
  BOOL: 'bool',
  INT: 'int',
  DECIMAL: 'decimal'
})

const isString = (v) => typeof v === 'string'
const isBoolean = (v) => typeof v === 'boolean'
const isIntegerNumber = (v) =>
  typeof v === 'number' && Number.isFinite(v) && Number.isInteger(v)
const isDecimalNumber = (v) => typeof v === 'number' && Number.isFinite(v)

// isValidUrl mirrors server settings.isURLOrEmpty / v11
// ConfigService::isUrlOrEmptyField: empty ok; reject path traversal ("..")
// and javascript:/data: pseudo-schemes; otherwise accept an http(s) absolute
// URL, a single-slash internal absolute path, or a bare relative path. It
// deliberately does no SSRF guarding — that stays server-side.
const urlRelPathRe = /^[A-Za-z0-9][A-Za-z0-9._/-]*$/
const urlWhitespaceRe = /[ \t\r\n]/
const isValidUrl = (v) => {
  if (!isString(v)) return false
  if (v === '') return true
  if (v.includes('..')) return false
  const lower = v.toLowerCase()
  if (lower.startsWith('javascript:') || lower.startsWith('data:')) return false
  if (lower.startsWith('http://') || lower.startsWith('https://')) {
    const rest = v.slice(v.indexOf('://') + 3)
    return rest.length > 0 && !urlWhitespaceRe.test(rest)
  }
  if (v.startsWith('/')) {
    if (v.startsWith('//') || v.startsWith('/\\')) return false
    return !urlWhitespaceRe.test(v)
  }
  return urlRelPathRe.test(v)
}

const label = (field) => field.label || field.name

// validateValue checks a single draft value against its field descriptor.
// Returns null when valid, otherwise a human-readable error message.
export function validateValue(field, value) {
  switch (field.type) {
    case FIELD_TYPE.STRING:
    case FIELD_TYPE.MULTILINE:
      if (!isString(value)) return `${label(field)} 必须是字符串`
      if (field.maxLen && value.length > field.maxLen) {
        return `${label(field)} 超出最大长度 ${field.maxLen}`
      }
      return null
    case FIELD_TYPE.URL:
      // Empty URL means "not configured" and is allowed.
      if (value === '') return null
      if (!isString(value)) return `${label(field)} 必须是字符串`
      if (field.maxLen && value.length > field.maxLen) {
        return `${label(field)} 超出最大长度 ${field.maxLen}`
      }
      if (!isValidUrl(value)) return `${label(field)} 不是合法的 http(s) 地址`
      return null
    case FIELD_TYPE.ENUM:
      if (!isString(value)) return `${label(field)} 必须是字符串`
      if (!field.enum || !field.enum.includes(value)) {
        return `${label(field)} 必须是以下之一: ${(field.enum || []).join(', ')}`
      }
      return null
    case FIELD_TYPE.BOOL:
      return isBoolean(value) ? null : `${label(field)} 必须是布尔值`
    case FIELD_TYPE.INT:
      if (!isIntegerNumber(value)) return `${label(field)} 必须是整数`
      if (field.min !== undefined && value < field.min) {
        return `${label(field)} 不能小于 ${field.min}`
      }
      if (field.max !== undefined && value > field.max) {
        return `${label(field)} 不能大于 ${field.max}`
      }
      return null
    case FIELD_TYPE.DECIMAL:
      if (!isDecimalNumber(value)) return `${label(field)} 必须是数字`
      if (value < 0) return `${label(field)} 不能小于 0`
      if (Math.abs(value * 100 - Math.round(value * 100)) > 1e-6) {
        return `${label(field)} 最多保留两位小数`
      }
      if (field.min !== undefined && value < field.min) {
        return `${label(field)} 不能小于 ${field.min}`
      }
      if (field.max !== undefined && value > field.max) {
        return `${label(field)} 不能大于 ${field.max}`
      }
      return null
    default:
      return `${field.name} 类型未知: ${field.type}`
  }
}

const isMaskedSecret = (field, value) =>
  field.secret === true && isString(value) && value === SECRET_MASK
const isEmptySecret = (field, value) => field.secret === true && value === ''

// maskForAdmin returns the admin view of stored values: non-empty secret fields
// are replaced with SECRET_MASK, empty secrets stay '' so the UI can tell
// "configured" from "unconfigured". Non-secret fields pass through unchanged.
export function maskForAdmin(values, fields) {
  const out = { ...values }
  for (const field of fields) {
    if (field.secret !== true) continue
    const v = out[field.name]
    if (isString(v) && v !== '') out[field.name] = SECRET_MASK
  }
  return out
}

// buildPatch validates a full draft against the field whitelist and computes the
// keys to submit. Fields absent from the draft are treated as "not submitted".
// A secret field submitted as SECRET_MASK or '' is treated as unchanged and
// omitted, so it can never overwrite (or clear) the stored value.
//
// Returns { patch, errors } where errors is an array of { name, message }.
export function buildPatch(draft, fields) {
  const patch = {}
  const errors = []
  for (const field of fields) {
    if (!Object.prototype.hasOwnProperty.call(draft, field.name)) continue
    const value = draft[field.name]
    if (isMaskedSecret(field, value) || isEmptySecret(field, value)) continue
    const err = validateValue(field, value)
    if (err) {
      errors.push({ name: field.name, message: err })
    } else {
      patch[field.name] = value
    }
  }
  return { patch, errors }
}
