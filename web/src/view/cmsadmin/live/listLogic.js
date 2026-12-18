// CMS admin live-channel page logic (pure, no requests, no Vue, no DOM).
//
// Frontend mirror of the D13 live-channel admin endpoints delivered by
// server/api/v1/live (v11 app/admin/controller/Live.php + LiveService.php +
// LiveListFilter + LiveListValidate + LiveIdsValidate, docs/reference/domains/
// 13-live.md A2 + C). Five halves, all injectable/pure so the page can be
// driven and tested without the network, a real store or Element Plus:
//
//   1. List query building — mirrors GET /admin/lives page/per_page plus the
//      cate_id/status/wd filter (LiveListFilter). Any other key is 422, so the
//      page can never send one.
//   2. Response envelope parsing — the admin endpoints run behind the GVA
//      interceptor (server/model/common/response + web/src/utils/request.js):
//      {code:0,data,msg} success, {code:7,data:{error},msg} error. The v11
//      frontend envelope {status,error,message,trace_id} is the *public* shape
//      and must NOT be mixed in here (docs/reference/raw/gva.md).
//   3. Channel write payload building — mirrors channelwrite.Decode +
//      Service.save: the top-level whitelist (cate_id/name/sub/en/pic/status/
//      is_locked/sort/level/blurb/content/urls/i18n), the urls line table
//      (sort 1–255 保号 / protocol ∈ {hls,flv,rtmp} / url http(s)|rtmp / ≤50)
//      and the i18n whitelist (name/sub/blurb/content).
//   4. Delete/batch payload building — DELETE /admin/lives body {ids:[...]}
//      and POST /admin/lives/batch body {ids, set{status/is_locked/sort/cate_id}}.
//   5. List state machine — drives loading/empty/error/forbidden and keeps the
//      page's reactive state in the shape the template observes.

// ---- Query-shape constants (LiveListValidate) -------------------------------

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const MAX_PAGE = 1000000000
export const MAX_ID = 4294967295

// live.status: 0 停用 / 1 启用 (v11 LiveService status default 1).
export const STATUS_OPTIONS = Object.freeze([
  { value: 0, label: '停用' },
  { value: 1, label: '启用' }
])

export const IS_LOCKED_OPTIONS = Object.freeze([
  { value: 0, label: '未锁定' },
  { value: 1, label: '锁定' }
])

// live.level: tinyint 0..9 (v11 LiveService LEVEL_MAX).
export const LEVEL_OPTIONS = Object.freeze(
  Array.from({ length: 10 }, (_, i) => ({ value: i, label: String(i) }))
)

// ---- Column-width / range caps (LiveService constants) ----------------------

export const NAME_MAX = 255
export const SUB_MAX = 255
export const EN_MAX = 255
export const PIC_MAX = 1024
export const BLURB_MAX = 255
export const CONTENT_MAX_BYTES = 65535
export const SORT_MAX = 65535
export const LEVEL_MAX = 9
export const MAX_BATCH_IDS = 1000

export const MAX_URLS = 50
export const MAX_URL_SORT = 255
export const URL_MAX = 1024
export const QUALITY_MAX = 30
export const I18N_FIELD_MAX = 255

export const PROTOCOLS = Object.freeze(['hls', 'flv', 'rtmp'])
export const URL_SCHEMES = Object.freeze(['http', 'https', 'rtmp'])
export const IMAGE_SCHEMES = Object.freeze(['http', 'https', 'mac'])

// Top-level write whitelist (v11 LiveService::ALLOWED_TOP_LEVEL_KEYS).
export const TOP_LEVEL_KEYS = Object.freeze([
  'cate_id',
  'name',
  'sub',
  'en',
  'pic',
  'status',
  'is_locked',
  'sort',
  'level',
  'blurb',
  'content',
  'urls',
  'i18n'
])

// live_i18n field whitelist (v11 LiveService::I18N_FIELDS).
export const I18N_FIELDS = Object.freeze(['name', 'sub', 'blurb', 'content'])

// Batch `set` whitelist (v11 LiveService::ALLOWED_BATCH_KEYS minus ids).
export const BATCH_SET_KEYS = Object.freeze([
  'status',
  'is_locked',
  'sort',
  'cate_id'
])

// ---- List filter descriptors (LiveListFilter::ALLOWED_KEYS) -----------------

const UINT = 'uint'
const STRING = 'string'

export const liveFilterFields = Object.freeze([
  { key: 'cate_id', label: '分类ID', kind: UINT, min: 0, max: MAX_ID },
  { key: 'status', label: '状态', kind: UINT, min: 0, max: 1 },
  { key: 'wd', label: '关键词', kind: STRING, maxLen: 100 }
])

const filterByKey = new Map(liveFilterFields.map((f) => [f.key, f]))

// ---- FormatCharGuard subset -------------------------------------------------
//
// The server rejects the full Unicode `\p{Cf}` class (except ZWNJ U+200C /
// ZWJ U+200D / SHY U+00AD) plus ASCII controls, DEL and U+2028/U+2029. The
// client mirrors the clearly-unsafe subset — ASCII controls, DEL, the two
// line/paragraph separators and the common bidi-override / zero-width / BOM
// code points. It is strictly a client-side pre-check; the server stays
// authoritative.
const DISALLOWED_FORMAT_RE =
  /[\u2028\u2029\u200B\u200E\u200F\u202A-\u202E\u2060\u2066-\u2069\u061C\uFEFF]/

export function hasDisallowedChar(value) {
  if (DISALLOWED_FORMAT_RE.test(value)) return true
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

// ---- Primitive parsers ------------------------------------------------------

// strict uint: PHP-native int >= 0, or a digit-only string without leading
// zeros (except "0" itself). Returns the number, or null when "not set",
// undefined when invalid.
export function parseStrictUint(raw) {
  if (raw === null || raw === undefined || raw === '') return null
  if (typeof raw === 'number') {
    return Number.isInteger(raw) && raw >= 0 ? raw : undefined
  }
  if (typeof raw !== 'string') return undefined
  if (!/^\d+$/.test(raw)) return undefined
  if (raw !== '0' && raw[0] === '0') return undefined
  return Number(raw)
}

export function parseUint(raw, min, max) {
  const n = parseStrictUint(raw)
  if (n === null) return null
  if (n === undefined || n < min || n > max) return undefined
  return n
}

// parseString mirrors v11 assertGuardedString: a string trimmed with PHP's
// default charlist, capped at maxLen runes (mb_strlen, i.e. code points) and
// free of format/control chars. `allowEmpty=false` additionally rejects an
// empty/blank result (the required-field rule, e.g. name).
export function parseString(raw, maxLen, allowEmpty = true) {
  if (raw === null || raw === undefined) return null
  if (typeof raw !== 'string') return undefined
  const v = raw.trim()
  if (Array.from(v).length > maxLen) return undefined
  if (hasDisallowedChar(v)) return undefined
  if (!allowEmpty && v === '') return undefined
  return v
}

function byteLength(value) {
  return new TextEncoder().encode(value).length
}

// urlSchemeAllowed mirrors v11 UrlSchemeGuard::isAllowedScheme over the live
// whitelist: a value with no scheme header is always allowed; a value with one
// is allowed only when the lowercased scheme is in allowedSchemes. The
// judgement decodes percent-encoding, HTML numeric char refs and the full-width
// colon so javascript%3A / javascript&#58; / javascript： all reduce to
// javascript: and are rejected; the original string is sent unchanged.
export function urlSchemeAllowed(url, allowedSchemes) {
  let n = url
  try {
    n = decodeURIComponent(url.replace(/%(?![0-9A-Fa-f]{2})/g, '%25'))
  } catch {
    n = url
  }
  n = n.replace(/&#(?:([0-9]+)|[xX]([0-9a-fA-F]+));?/g, (_, dec, hex) =>
    String.fromCharCode(dec ? parseInt(dec, 10) : parseInt(hex, 16))
  )
  n = n.replace(/\uFF1A/g, ':')
  const m = n.match(/^([A-Za-z][A-Za-z0-9+.-]*):/)
  if (!m) return true
  return allowedSchemes.includes(m[1].toLowerCase())
}

// ---- List query building ----------------------------------------------------

export function validateFilterValue(field, raw) {
  if (field.kind === UINT) {
    return { ok: true, value: parseUint(raw, field.min, field.max) }
  }
  if (field.kind === STRING) {
    return { ok: true, value: parseString(raw, field.maxLen) }
  }
  return { ok: false, message: `${field.label} 类型未知: ${field.kind}` }
}

export function normalizeFilters(draft) {
  const out = {}
  const errors = []
  for (const key of Object.keys(draft || {})) {
    const field = filterByKey.get(key)
    if (!field) {
      errors.push({ field: key, message: `未知筛选字段: ${key}` })
      continue
    }
    const raw = draft[key]
    if (raw === null || raw === undefined || raw === '') continue
    const res = validateFilterValue(field, raw)
    if (res.value === undefined) {
      errors.push({ field: key, message: `${field.label} 取值不合法` })
    } else {
      out[key] = res.value
    }
  }
  return { filters: out, errors }
}

// buildListQuery validates the page state and produces the GET query params for
// /admin/lives. Only submitted filter fields are included; page/per_page are
// always present. The admin list has no order/repeat keys (they would 422).
export function buildListQuery({
  page = DEFAULT_PAGE,
  perPage = DEFAULT_PER_PAGE,
  filters = {}
} = {}) {
  const { filters: normalized, errors } = normalizeFilters(filters)
  if (errors.length) return { ok: false, query: null, errors }

  const pageNum = parseUint(page, 1, MAX_PAGE)
  if (pageNum === undefined || pageNum === null) {
    return { ok: false, query: null, errors: [{ field: 'page', message: 'page 必须是大于等于 1 的整数' }] }
  }
  const perPageNum = parseUint(perPage, 1, MAX_PER_PAGE)
  if (perPageNum === undefined || perPageNum === null) {
    return {
      ok: false,
      query: null,
      errors: [{ field: 'per_page', message: `per_page 必须在 1 到 ${MAX_PER_PAGE} 之间` }]
    }
  }
  return {
    ok: true,
    query: { page: pageNum, per_page: perPageNum, ...normalized },
    errors: []
  }
}

// ---- GVA response envelope (management envelope) ----------------------------

function makeError(code, message, httpStatus) {
  return { ok: false, code, message, httpStatus }
}

function readMachineError(data) {
  return data && typeof data === 'object' && typeof data.error === 'string'
    ? data.error
    : null
}

function statusCode(status) {
  if (status === 401) return 'unauthorized'
  if (status === 403) return 'forbidden'
  if (status === 422) return 'validation_failed'
  if (status === 404) return 'not_found'
  return `http_${status}`
}

export const PERMISSION_DENIED_MSG = '权限不足'

// parseGvaResponse parses whatever the shared request layer resolves/rejects
// into a normalized result. Success (code===0) → {ok:true, data}; failure →
// {ok:false, code, message, httpStatus}. The machine code lives in data.error
// (live.admin writeAdminError); Casbin denial arrives as HTTP 200 + code 7 +
// msg "权限不足" with no machine code.
export function parseGvaResponse(res, httpStatus = 200) {
  if (!res || typeof res !== 'object') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  const envelope = typeof res.code === 'number' ? res : res.data
  if (!envelope || typeof envelope !== 'object' || typeof envelope.code !== 'number') {
    return makeError('invalid_response', '响应格式不正确', httpStatus)
  }
  if (envelope.code === 0) {
    return { ok: true, data: envelope.data, httpStatus }
  }
  const machine = readMachineError(envelope.data)
  const message =
    typeof envelope.msg === 'string' && envelope.msg ? envelope.msg : '请求失败'
  const code = machine || (message === PERMISSION_DENIED_MSG ? 'forbidden' : 'error')
  return makeError(code, message, httpStatus)
}

export function parseHttpError(err) {
  const resp = err && err.response
  if (!resp) {
    return makeError('network', '网络请求失败', 0)
  }
  const status = resp.status
  const data = resp.data
  if (data && typeof data === 'object' && typeof data.code === 'number') {
    const machine = readMachineError(data.data)
    const message =
      typeof data.msg === 'string' && data.msg ? data.msg : resp.statusText || '请求失败'
    return makeError(machine || statusCode(status), message, status)
  }
  const message =
    (data && typeof data === 'object' && (data.msg || data.message)) ||
    resp.statusText ||
    '请求失败'
  return makeError(statusCode(status), message, status)
}

// parseListData strictly parses the GVA `data` payload {items, pagination}.
export function parseListData(data) {
  if (!data || typeof data !== 'object') {
    return makeError('invalid_response', '响应格式不正确', 200)
  }
  if (!Array.isArray(data.items)) {
    return makeError('invalid_response', '响应格式不正确（缺少 items）', 200)
  }
  const p = data.pagination
  if (!p || typeof p !== 'object') {
    return makeError('invalid_response', '响应格式不正确（缺少 pagination）', 200)
  }
  return {
    ok: true,
    items: data.items,
    pagination: {
      page: Number(p.page ?? DEFAULT_PAGE),
      per_page: Number(p.per_page ?? DEFAULT_PER_PAGE),
      total: Number(p.total ?? 0),
      total_pages: Number(p.total_pages ?? 0)
    }
  }
}

// ---- Channel write payload (create/update) ----------------------------------

// validateUrls mirrors channels.NormalizeURLs (v11 LiveService::normalizeUrls):
// ≤50 entries; each {sort?, quality, protocol, url}; quality required non-empty
// ≤30 runes; protocol ∈ {hls,flv,rtmp} (case-sensitive); url required non-empty
// ≤1024 runes with an allowed scheme (http/https/rtmp, or no scheme); sort
// optional, native integer 1..255, unique within the batch. Missing sorts are
// omitted so the server allocates them gap-preserving (保号).
export function validateUrls(raw) {
  const errors = []
  if (raw === null || raw === undefined) return { ok: true, urls: [], errors }
  if (!Array.isArray(raw)) {
    return { ok: false, urls: null, errors: [{ field: 'urls', message: '线路必须是数组' }] }
  }
  if (raw.length > MAX_URLS) {
    return { ok: false, urls: null, errors: [{ field: 'urls', message: `线路最多 ${MAX_URLS} 条` }] }
  }
  const urls = []
  const seen = new Set()
  raw.forEach((row, i) => {
    const entry = row && typeof row === 'object' ? row : {}
    const quality = parseString(entry.quality, QUALITY_MAX, false)
    if (quality === undefined || quality === null) {
      errors.push({ field: `urls[${i}].quality`, message: '清晰度必填且不超过 30 个字符' })
    }
    const protocol = entry.protocol
    if (typeof protocol !== 'string' || !PROTOCOLS.includes(protocol)) {
      errors.push({ field: `urls[${i}].protocol`, message: `协议只能是 ${PROTOCOLS.join('/')}` })
    }
    const url = parseString(entry.url, URL_MAX, false)
    if (url === undefined || url === null) {
      errors.push({ field: `urls[${i}].url`, message: '地址必填且不超过 1024 个字符' })
    } else if (!urlSchemeAllowed(url, URL_SCHEMES)) {
      errors.push({ field: `urls[${i}].url`, message: '地址协议只能是 http(s)/rtmp' })
    }

    let sort = null
    if (entry.sort !== null && entry.sort !== undefined && entry.sort !== '') {
      const s = parseUint(entry.sort, 1, MAX_URL_SORT)
      if (s === undefined || s === null) {
        errors.push({ field: `urls[${i}].sort`, message: '线路号必须是 1-255 的整数' })
      } else if (seen.has(s)) {
        errors.push({ field: `urls[${i}].sort`, message: '线路号不能重复' })
      } else {
        seen.add(s)
        sort = s
      }
    }

    urls.push({
      ...(sort !== null ? { sort } : {}),
      quality: quality ?? '',
      protocol,
      url: url ?? ''
    })
  })
  return { ok: errors.length === 0, urls, errors }
}

// validateI18n mirrors the i18n whitelist (v11 ContentI18nRepository::normalize
// over name/sub/blurb/content). The form edits a flat list [{lang,name,sub,
// blurb,content}]; this converts it to the wire map {lang:{name,sub,blurb,
// content}}. lang is required; name/sub/blurb ≤255 runes format-guarded;
// content ≤65535 bytes.
//
// originalLangs (optional) lists the language codes present on the channel
// before this edit. Any of them that is absent from `raw` is emitted as
// {lang: null} — the explicit delete channel in v11 ContentI18nRepository::
// normalize and channelwrite.normalizeI18n. Without it the backend applies
// keep-if-absent semantics and a removed translation silently survives.
export function validateI18n(raw, originalLangs = null) {
  const errors = []
  if (raw === null || raw === undefined) return { ok: true, i18n: {}, errors }
  if (!Array.isArray(raw)) {
    return { ok: false, i18n: null, errors: [{ field: 'i18n', message: '译文必须是数组' }] }
  }
  const out = {}
  raw.forEach((row, i) => {
    const entry = row && typeof row === 'object' ? row : {}
    const lang = typeof entry.lang === 'string' ? entry.lang.trim() : ''
    if (!lang) {
      errors.push({ field: `i18n[${i}].lang`, message: '语言代码必填' })
      return
    }
    if (Object.prototype.hasOwnProperty.call(out, lang)) {
      errors.push({ field: `i18n[${i}].lang`, message: `语言代码 ${lang} 重复` })
      return
    }
    const name = parseString(entry.name, I18N_FIELD_MAX)
    const sub = parseString(entry.sub, I18N_FIELD_MAX)
    const blurb = parseString(entry.blurb, I18N_FIELD_MAX)
    if (name === undefined || sub === undefined || blurb === undefined) {
      errors.push({ field: `i18n[${i}]`, message: '名称/副标题/简介须为合法字符串' })
    }
    const content = entry.content ?? ''
    if (typeof content !== 'string') {
      errors.push({ field: `i18n[${i}].content`, message: '正文必须是字符串' })
    } else if (byteLength(content) > CONTENT_MAX_BYTES) {
      errors.push({ field: `i18n[${i}].content`, message: '正文超出长度限制' })
    }
    out[lang] = {
      name: name ?? '',
      sub: sub ?? '',
      blurb: blurb ?? '',
      content
    }
  })
  if (Array.isArray(originalLangs)) {
    for (const lang of originalLangs) {
      if (typeof lang === 'string' && lang && !Object.prototype.hasOwnProperty.call(out, lang)) {
        out[lang] = null
      }
    }
  }
  return { ok: errors.length === 0, i18n: out, errors }
}

// buildChannelPayload validates a full form draft and produces the POST/PUT
// body for /admin/lives. The form always submits the complete whitelist
// (full-payload semantics), so cate_id and name are required here; urls has
// full-replace semantics (empty list clears), i18n upserts the listed languages.
// originalI18nLangs (edit only) carries the language codes that existed before
// the edit; any removed language is sent as {lang: null} so the backend deletes
// it instead of keep-if-absent.
export function buildChannelPayload(draft = {}, originalI18nLangs = null) {
  const errors = []
  const payload = {}

  const cateID = parseUint(draft.cate_id, 0, MAX_ID)
  if (cateID === undefined || cateID === null) {
    errors.push({ field: 'cate_id', message: '分类ID 必填，且须为 0 或正整数' })
  } else {
    payload.cate_id = cateID
  }

  const name = parseString(draft.name, NAME_MAX, false)
  if (name === undefined || name === null) {
    errors.push({ field: 'name', message: '名称必填，且不超过 255 个字符' })
  } else {
    payload.name = name
  }

  for (const [key, max] of [
    ['sub', SUB_MAX],
    ['en', EN_MAX],
    ['blurb', BLURB_MAX]
  ]) {
    const v = parseString(draft[key], max)
    if (v === undefined) {
      errors.push({ field: key, message: `${key} 必须是合法字符串` })
    } else {
      payload[key] = v ?? ''
    }
  }

  const pic = parseString(draft.pic, PIC_MAX)
  if (pic === undefined) {
    errors.push({ field: 'pic', message: '封面地址必须是合法字符串' })
  } else if (pic && pic !== '' && !urlSchemeAllowed(pic, IMAGE_SCHEMES)) {
    errors.push({ field: 'pic', message: '封面地址协议只能是 http(s)/mac' })
  } else {
    payload.pic = pic ?? ''
  }

  const status = parseUint(draft.status ?? 1, 0, 1)
  if (status === undefined || status === null) {
    errors.push({ field: 'status', message: '状态只能是 0 或 1' })
  } else {
    payload.status = status
  }

  const isLocked = parseUint(draft.is_locked ?? 0, 0, 1)
  if (isLocked === undefined || isLocked === null) {
    errors.push({ field: 'is_locked', message: '锁定只能是 0 或 1' })
  } else {
    payload.is_locked = isLocked
  }

  const sort = parseUint(draft.sort ?? 0, 0, SORT_MAX)
  if (sort === undefined || sort === null) {
    errors.push({ field: 'sort', message: `排序必须在 0 到 ${SORT_MAX} 之间` })
  } else {
    payload.sort = sort
  }

  const level = parseUint(draft.level ?? 0, 0, LEVEL_MAX)
  if (level === undefined || level === null) {
    errors.push({ field: 'level', message: `推荐位必须在 0 到 ${LEVEL_MAX} 之间` })
  } else {
    payload.level = level
  }

  const content = draft.content ?? ''
  if (typeof content !== 'string') {
    errors.push({ field: 'content', message: '正文必须是字符串' })
  } else if (byteLength(content) > CONTENT_MAX_BYTES) {
    errors.push({ field: 'content', message: '正文超出长度限制' })
  } else {
    payload.content = content
  }

  const urls = validateUrls(draft.urls)
  if (!urls.ok) errors.push(...urls.errors)
  else payload.urls = urls.urls

  const i18n = validateI18n(draft.i18n, originalI18nLangs)
  if (!i18n.ok) errors.push(...i18n.errors)
  else payload.i18n = i18n.i18n

  if (errors.length) return { ok: false, payload: null, errors }
  return { ok: true, payload, errors: [] }
}

// ---- Delete / batch payloads ------------------------------------------------

function validateIdList(ids) {
  if (!Array.isArray(ids) || ids.length === 0) {
    return { ok: false, out: null, message: '请选择要操作的频道' }
  }
  if (ids.length > MAX_BATCH_IDS) {
    return { ok: false, out: null, message: `一次最多操作 ${MAX_BATCH_IDS} 个` }
  }
  const out = []
  for (const id of ids) {
    const n = parseUint(id, 1, MAX_ID)
    if (n === undefined || n === null) {
      return { ok: false, out: null, message: '频道ID 必须是正整数' }
    }
    out.push(n)
  }
  return { ok: true, out, message: null }
}

export function buildDeletePayload(ids) {
  const res = validateIdList(ids)
  if (!res.ok) return { ok: false, payload: null, errors: [{ field: 'ids', message: res.message }] }
  return { ok: true, payload: { ids: res.out }, errors: [] }
}

export function buildBatchPayload(ids, set = {}) {
  const idRes = validateIdList(ids)
  if (!idRes.ok) {
    return { ok: false, payload: null, errors: [{ field: 'ids', message: idRes.message }] }
  }
  const errors = []
  const setObj = {}
  const keys = Object.keys(set || {})
  if (keys.length === 0) {
    errors.push({ field: 'set', message: '请至少选择一项要修改的字段' })
  }
  for (const key of keys) {
    if (!BATCH_SET_KEYS.includes(key)) {
      errors.push({ field: 'set', message: `未知批改字段: ${key}` })
      continue
    }
    const raw = set[key]
    if (raw === null || raw === undefined || raw === '') continue
    if (key === 'status' || key === 'is_locked') {
      const v = parseUint(raw, 0, 1)
      if (v === undefined) errors.push({ field: key, message: `${key} 只能是 0 或 1` })
      else setObj[key] = v
    } else if (key === 'sort') {
      const v = parseUint(raw, 0, SORT_MAX)
      if (v === undefined) errors.push({ field: key, message: `排序必须在 0 到 ${SORT_MAX} 之间` })
      else setObj[key] = v
    } else if (key === 'cate_id') {
      const v = parseUint(raw, 1, MAX_ID)
      if (v === undefined || v === null) {
        errors.push({ field: key, message: '分类ID 必须是正整数' })
      } else {
        setObj[key] = v
      }
    }
  }
  if (Object.keys(setObj).length === 0 && errors.length === 0) {
    errors.push({ field: 'set', message: '请至少填写一项要修改的值' })
  }
  if (errors.length) return { ok: false, payload: null, errors }
  return { ok: true, payload: { ids: idRes.out, set: setObj }, errors: [] }
}

// ---- List state machine (injectable fetch, testable without Vue) ------------

export function createListModel({ fetchPage, state = null } = {}) {
  state =
    state || {
      phase: 'idle', // idle | loading | success | empty | error | forbidden
      items: [],
      pagination: { page: DEFAULT_PAGE, per_page: DEFAULT_PER_PAGE, total: 0, total_pages: 0 },
      error: null,
      query: { page: DEFAULT_PAGE, perPage: DEFAULT_PER_PAGE, filters: {} }
    }

  const setQuery = (next) => {
    state.query = { ...state.query, ...next }
  }

  async function load() {
    const built = buildListQuery(state.query)
    if (!built.ok) {
      state.phase = 'error'
      state.error = { code: 'validation_failed', message: built.errors[0].message }
      state.items = []
      return state
    }
    state.phase = 'loading'
    state.error = null
    let result
    try {
      result = await fetchPage(built.query)
    } catch (err) {
      result = parseHttpError(err)
    }
    if (!result.ok) {
      state.items = []
      state.error = { code: result.code, message: result.message }
      state.phase =
        result.code === 'forbidden' || result.httpStatus === 403 ? 'forbidden' : 'error'
      return state
    }
    state.items = result.items
    state.pagination = result.pagination
    state.error = null
    state.phase = result.items.length === 0 ? 'empty' : 'success'
    return state
  }

  return { state, setQuery, load }
}

// ---- Display helpers ---------------------------------------------------------

export function statusLabel(status) {
  const found = STATUS_OPTIONS.find((s) => s.value === Number(status))
  return found ? found.label : String(status)
}

export function statusTagType(status) {
  return Number(status) === 1 ? 'success' : 'info'
}

export function formatErrorTitle(error) {
  return error && typeof error.message === 'string' ? error.message : '加载失败'
}

// parseDeletedCount extracts the deleted count from DELETE /admin/lives.
export function parseDeletedCount(data) {
  if (!data || typeof data !== 'object' || typeof data.deleted !== 'number') {
    return null
  }
  return data.deleted
}

// parseBatchResult extracts {matched, updated} from POST /admin/lives/batch.
export function parseBatchResult(data) {
  if (!data || typeof data !== 'object') return null
  return {
    matched: Number(data.matched ?? 0),
    updated: Number(data.updated ?? 0)
  }
}
