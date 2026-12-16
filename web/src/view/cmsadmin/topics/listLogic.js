// CMS admin 专题分页列表逻辑（纯函数，无请求、无 Vue、无 DOM）。
//
// 这是 GET /admin/topics（专题分页列表，V19984）的前端镜像：查询参数构建与
// 校验、GVA 管理端响应信封归一化、错误状态分类。全部可注入、可脱离网络与
// 真实数据独立测试。
//
// 契约来源：
//   - 查询参数：v11 `TopicListValidate`（page≥1 / per_page 1..100 / recycle
//     0|1）与 `TopicListFilter`（status 0|1、wd≤100 且不含格式/控制字符、
//     recycle 0|1）。
//   - 响应：GVA 管理端信封 `{code,data,msg}`（code===0 成功），`data` 为
//     `{items, pagination}`，其中 `items` 元素为精简列表视图字段
//     `id/name/en/status/sort/level/pic/hits/hits_day/hits_week/hits_month/
//     updated_at/recycled_at`（`recycled_at` 可为 null），`pagination` 为
//     `{page,per_page,total,total_pages}`。错误由 HTTP 状态码区分
//     401/403/422/5xx（对应 `unauthenticated/forbidden/validation/server`）。

export const DEFAULT_PAGE = 1
export const DEFAULT_PER_PAGE = 20
export const MAX_PER_PAGE = 100
export const MAX_WD_LENGTH = 100

// 专题 status 语义：0=隐藏 1=显示（与 actor 的 0=待审 1=已审 不同）。
export const TOPIC_STATUS = Object.freeze({ HIDDEN: 0, VISIBLE: 1 })

// v11 `FormatCharGuard::hasDisallowedChar` 的单行文本规则：ASCII 控制字符
// (\x00-\x1F) 与 DEL (\x7F)、Unicode 行/段分隔符 U+2028/U+2029、整个 Unicode
// Cf（Format）类别，但显式放行 ZWNJ(U+200C)/ZWJ(U+200D)/SHY(U+00AD)。
// Node 22 支持带 u 标志的 \p{Cf} 属性转义。用 String.raw + RegExp 构造，
// 避免把控制字符直接写进源码字面量（ESLint no-control-regex /
// no-misleading-character-class 会误报，且源码可读性更差）。
const DISALLOWED_CHAR_RE = new RegExp(
  String.raw`[\x00-\x1F\x7F\u2028\u2029]|(?!\u200C|\u200D|\u00AD)\p{Cf}`,
  'u'
)

// hasDisallowedChar 判断单行文本是否含被拦截的格式/控制字符（同 v11）。
export function hasDisallowedChar(value) {
  return DISALLOWED_CHAR_RE.test(String(value))
}

// isStrictUint 镜像 v11 `TopicListFilter::isStrictUint`：非负整数，或「不含
// 前导零」的数字串（"0" 本身除外）。前端还额外接受布尔 false/true 映射为
// 0/1（供 el-switch 直接传入）。
function isStrictUint(value) {
  if (typeof value === 'number') return Number.isInteger(value) && value >= 0
  if (typeof value === 'string') return /^(0|[1-9][0-9]*)$/.test(value)
  return false
}

// buildQuery 把页面的筛选/分页状态整理成合法查询参数，并返回逐字段错误。
//
//   input: { page, perPage, status, wd, recycle }
//   return: { params, errors }
//     - params  仅在全部合法时可用；出错时仍返回已成功解析的键，调用方应
//               以 errors.length === 0 判定是否发起请求。
//     - errors  [{ field, message }]
//
// 与 v11 的差异（有意）：wd 去首尾空白后为空则不发送（v11 会发送空串，但
// 语义上等价于未筛选）；布尔 recycle 直接映射为 0/1。
export function buildQuery(input = {}) {
  const errors = []
  const params = {}
  const { page, perPage, status, wd, recycle } = input

  // page：整数且 ≥1，缺省 1
  if (page === undefined || page === null || page === '') {
    params.page = DEFAULT_PAGE
  } else if (!isStrictUint(page) || Number(page) < 1) {
    errors.push({ field: 'page', message: 'page 必须是大于等于 1 的整数' })
  } else {
    params.page = Number(page)
  }

  // per_page：整数 1..100，缺省 20
  if (perPage === undefined || perPage === null || perPage === '') {
    params.per_page = DEFAULT_PER_PAGE
  } else if (
    !isStrictUint(perPage) ||
    Number(perPage) < 1 ||
    Number(perPage) > MAX_PER_PAGE
  ) {
    errors.push({
      field: 'per_page',
      message: `per_page 必须是 1 到 ${MAX_PER_PAGE} 之间的整数`
    })
  } else {
    params.per_page = Number(perPage)
  }

  // recycle：0|1，缺省 0（正常列表，不含回收站）
  if (recycle === undefined || recycle === null || recycle === '') {
    params.recycle = 0
  } else if (recycle === 0 || recycle === '0' || recycle === false) {
    params.recycle = 0
  } else if (recycle === 1 || recycle === '1' || recycle === true) {
    params.recycle = 1
  } else {
    errors.push({ field: 'recycle', message: 'recycle 只能是 0 或 1' })
  }

  // status：0|1，可选
  if (status !== undefined && status !== null && status !== '') {
    if (!isStrictUint(status) || Number(status) > 1) {
      errors.push({ field: 'status', message: 'status 只能是 0 或 1' })
    } else {
      params.status = Number(status)
    }
  }

  // wd：≤100 字符、不含格式/控制字符，可选（去首尾空白，空则不发送）
  if (wd !== undefined && wd !== null && wd !== '') {
    if (typeof wd !== 'string') {
      errors.push({ field: 'wd', message: 'wd 必须是字符串' })
    } else {
      const trimmed = wd.trim()
      if (trimmed.length > MAX_WD_LENGTH || hasDisallowedChar(trimmed)) {
        errors.push({
          field: 'wd',
          message: `wd 不能超过 ${MAX_WD_LENGTH} 字符且不能包含控制字符`
        })
      } else if (trimmed !== '') {
        params.wd = trimmed
      }
    }
  }

  return { params, errors }
}

// normalizePage 归一化 GVA 管理端响应信封（code===0 成功），提取 items 与
// pagination。返回 { ok, items, pagination } 或 { ok:false, kind, message }。
// 只做形状校验，不做字段级重写——列表字段原样透传，禁止伪造数据。
export function normalizePage(payload) {
  if (!payload || typeof payload !== 'object') {
    return { ok: false, kind: 'malformed', message: '响应不是有效对象' }
  }
  if (payload.code !== 0) {
    return {
      ok: false,
      kind: 'unexpected',
      message: (payload && payload.msg) || '接口返回失败'
    }
  }
  const data = payload.data
  if (!data || typeof data !== 'object') {
    return { ok: false, kind: 'malformed', message: '响应缺少 data' }
  }
  const { items, pagination } = data
  if (!Array.isArray(items)) {
    return { ok: false, kind: 'malformed', message: '响应 items 不是数组' }
  }
  if (!pagination || typeof pagination !== 'object') {
    return { ok: false, kind: 'malformed', message: '响应缺少 pagination' }
  }
  return { ok: true, items, pagination }
}

// classifyError 把 axios 错误映射为可展示的状态。返回
// { ok:false, kind, message }，kind 取值：
//   network | unauthenticated | forbidden | validation | server | unknown
export function classifyError(error) {
  const resp = error && error.response
  if (!resp) {
    return { ok: false, kind: 'network', message: '网络不可用或服务未响应' }
  }
  const status = resp.status
  const body =
    resp.data && typeof resp.data === 'object' ? resp.data : {}
  const message = body.msg || ''
  if (status === 401) {
    return {
      ok: false,
      kind: 'unauthenticated',
      message: message || '未登录或登录已过期'
    }
  }
  if (status === 403) {
    return { ok: false, kind: 'forbidden', message: message || '无 topic.read 权限' }
  }
  if (status === 422) {
    return { ok: false, kind: 'validation', message: message || '请求参数不合法' }
  }
  if (status >= 500) {
    return { ok: false, kind: 'server', message: message || '服务端错误' }
  }
  return {
    ok: false,
    kind: 'unknown',
    message: message || `请求失败 (${status})`
  }
}

// statusLabel / statusTagType：列表展示辅助，保持模板简洁且可独立测试。
export function statusLabel(status) {
  return status === TOPIC_STATUS.HIDDEN ? '隐藏' : '显示'
}

export function statusTagType(status) {
  return status === TOPIC_STATUS.HIDDEN ? 'info' : 'success'
}
