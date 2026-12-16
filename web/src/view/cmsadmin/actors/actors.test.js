import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

import {
  ACTOR_LIST_ENDPOINT,
  FILTER_KEYS,
  PIC_FILTER_VALUES,
  ActorListError,
  buildQuery,
  parseListResponse,
  toActorListError,
  fetchActors
} from './actors.js'

const here = dirname(fileURLToPath(import.meta.url))

// 合成样本：不含真实凭据、真实业务数据，不发网络请求。
const sampleItem = {
  id: 1,
  type_id: 3,
  type_id_1: 0,
  name: '张三',
  en: 'Zhang San',
  status: 1,
  level: 3,
  is_locked: 0,
  pic: '',
  hits: 42,
  hits_day: 1,
  hits_week: 2,
  hits_month: 3,
  updated_at: '2026-09-10 12:00:00',
  recycled_at: null
}

const okEnvelope = (overrides = {}) => ({
  status: 'ok',
  data: {
    items: [sampleItem],
    pagination: { page: 1, per_page: 20, total: 1, total_pages: 1 }
  },
  trace_id: 't-1',
  ...overrides
})

describe('SFC 编译（index.vue）', () => {
  test('index.vue 可被 @vue/compiler-sfc 解析与编译', () => {
    const source = readFileSync(join(here, 'index.vue'), 'utf8')
    const { descriptor, errors } = parse(source, { filename: 'index.vue' })
    assert.deepEqual(errors, [])
    assert.ok(descriptor.scriptSetup || descriptor.script, '缺少 script 块')
    assert.ok(descriptor.template, '缺少 template 块')

    const script = compileScript(descriptor, { id: 'actors-index' })
    assert.ok(script.content.length > 0)

    const tpl = compileTemplate({
      id: 'actors-index',
      source: descriptor.template.content,
      filename: 'index.vue',
      scoped: descriptor.styles.some((s) => s.scoped)
    })
    assert.deepEqual(tpl.errors, [])
    assert.ok(tpl.code.length > 0)
  })

  test('index.vue 引用了本地纯逻辑模块（交互逻辑可注入测试）', () => {
    const source = readFileSync(join(here, 'index.vue'), 'utf8')
    assert.ok(source.includes("from './actors.js'"))
    assert.ok(source.includes("fetchActors(service"))
  })
})

describe('buildQuery（查询分页按契约）', () => {
  test('默认 page=1/per_page=20，无筛选键', () => {
    assert.deepEqual(buildQuery({}), { page: 1, per_page: 20 })
  })

  test('透传合法筛选键并归一化（wd trim、recycle 0/1）', () => {
    assert.deepEqual(
      buildQuery({
        page: 2,
        perPage: 50,
        filters: {
          type_id: 3,
          status: 1,
          level: 5,
          pic: 'empty',
          wd: '  张三  ',
          recycle: 1
        }
      }),
      {
        page: 2,
        per_page: 50,
        type_id: 3,
        status: 1,
        level: 5,
        pic: 'empty',
        wd: '张三',
        recycle: 1
      }
    )
  })

  test('status=0 与 recycle=0 是有效值，不被丢弃', () => {
    assert.equal(buildQuery({ filters: { status: 0 } }).status, 0)
    assert.equal(buildQuery({ filters: { recycle: '0' } }).recycle, 0)
  })

  test('未知筛选键 → 422 validation_failed（负例）', () => {
    assert.throws(
      () => buildQuery({ filters: { foo: 'bar' } }),
      (e) =>
        e instanceof ActorListError &&
        e.code === 'validation_failed' &&
        e.httpStatus === 422 &&
        e.field === 'foo'
    )
  })

  test('per_page 越界 → 422（负例）', () => {
    assert.throws(() => buildQuery({ perPage: 0 }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ perPage: 101 }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ perPage: 'abc' }), (e) => e.httpStatus === 422)
  })

  test('type_id 非法 → 422（负例）', () => {
    assert.throws(() => buildQuery({ filters: { type_id: 0 } }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ filters: { type_id: 65536 } }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ filters: { type_id: '01' } }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ filters: { type_id: 'abc' } }), (e) => e.httpStatus === 422)
  })

  test('level 越界 → 422（负例）', () => {
    assert.throws(() => buildQuery({ filters: { level: 10 } }), (e) => e.httpStatus === 422)
    assert.equal(buildQuery({ filters: { level: 9 } }).level, 9)
  })

  test('pic 枚举非法 → 422（负例）', () => {
    assert.throws(() => buildQuery({ filters: { pic: 'weird' } }), (e) => e.httpStatus === 422)
    for (const v of PIC_FILTER_VALUES) {
      assert.equal(buildQuery({ filters: { pic: v } }).pic, v)
    }
  })

  test('wd 超长 → 422（负例）', () => {
    assert.throws(
      () => buildQuery({ filters: { wd: 'x'.repeat(101) } }),
      (e) => e.httpStatus === 422
    )
    assert.equal(buildQuery({ filters: { wd: 'x'.repeat(100) } }).wd.length, 100)
  })

  test('recycle 非法 → 422（负例）', () => {
    assert.throws(() => buildQuery({ filters: { recycle: 2 } }), (e) => e.httpStatus === 422)
    assert.throws(() => buildQuery({ filters: { recycle: 'yes' } }), (e) => e.httpStatus === 422)
  })

  test('FILTER_KEYS 与契约白名单一致', () => {
    assert.deepEqual(FILTER_KEYS, ['type_id', 'status', 'level', 'pic', 'wd', 'recycle'])
    assert.deepEqual(PIC_FILTER_VALUES, ['empty', 'external', 'sync_failed'])
  })
})

describe('parseListResponse（共享信封解析）', () => {
  test('成功信封（axios 响应包装）→ items + pagination + traceId', () => {
    const res = parseListResponse({ data: okEnvelope() })
    assert.equal(res.items.length, 1)
    assert.equal(res.items[0].name, '张三')
    assert.deepEqual(res.pagination, { page: 1, perPage: 20, total: 1, totalPages: 1 })
    assert.equal(res.traceId, 't-1')
  })

  test('成功信封（裸信封）也可解析', () => {
    const res = parseListResponse(okEnvelope())
    assert.equal(res.items.length, 1)
    assert.equal(res.pagination.total, 1)
  })

  test('空列表：items=[]，total=0（空态）', () => {
    const res = parseListResponse(
      okEnvelope({
        data: { items: [], pagination: { page: 1, per_page: 20, total: 0, total_pages: 0 } }
      })
    )
    assert.deepEqual(res.items, [])
    assert.equal(res.pagination.total, 0)
    assert.equal(res.pagination.totalPages, 0)
  })

  test('缺失 pagination 时回退默认且 totalPages 计算正确', () => {
    const res = parseListResponse(
      okEnvelope({ data: { items: [], pagination: { page: 2, per_page: 20, total: 41 } } })
    )
    assert.equal(res.pagination.totalPages, 3)
  })

  test('错误信封 422 → 抛 validation_failed', () => {
    assert.throws(
      () =>
        parseListResponse({
          data: { status: 'error', error: 'validation_failed', message: 'page 必须是整数' }
        }),
      (e) =>
        e instanceof ActorListError &&
        e.code === 'validation_failed' &&
        e.httpStatus === 422
    )
  })

  test('错误信封 403 → 抛 forbidden（权限反例）', () => {
    assert.throws(
      () => parseListResponse({ data: { status: 'error', error: 'forbidden', message: '无权限' } }),
      (e) => e.code === 'forbidden' && e.httpStatus === 403
    )
  })

  test('错误信封 401 → 抛 unauthenticated（身份反例）', () => {
    assert.throws(
      () =>
        parseListResponse({ data: { status: 'error', error: 'unauthenticated', message: '未登录' } }),
      (e) => e.code === 'unauthenticated' && e.httpStatus === 401
    )
  })

  test('非法响应（无共享信封）→ 抛 invalid_response', () => {
    assert.throws(() => parseListResponse({ data: { foo: 1 } }), (e) => e instanceof ActorListError)
    assert.throws(() => parseListResponse(null), (e) => e instanceof ActorListError)
  })
})

describe('fetchActors（注入 transport 的交互逻辑）', () => {
  test('按契约发起 GET /admin/actors 并解析', async () => {
    const calls = []
    const transport = async (config) => {
      calls.push(config)
      return { data: okEnvelope() }
    }
    const result = await fetchActors(transport, {
      page: 2,
      perPage: 20,
      filters: { status: 1 }
    })
    assert.equal(calls.length, 1)
    assert.equal(calls[0].url, ACTOR_LIST_ENDPOINT)
    assert.equal(calls[0].method, 'get')
    assert.deepEqual(calls[0].params, { page: 2, per_page: 20, status: 1 })
    assert.equal(result.items.length, 1)
    assert.equal(result.pagination.total, 1)
  })

  test('transport 拒绝 403 → ActorListError(forbidden)', async () => {
    const err = new Error('forbidden')
    err.response = { status: 403, data: { status: 'error', error: 'forbidden', message: '无权限' } }
    const transport = async () => {
      throw err
    }
    await assert.rejects(
      () => fetchActors(transport, {}),
      (e) =>
        e instanceof ActorListError && e.code === 'forbidden' && e.httpStatus === 403
    )
  })

  test('transport 拒绝 401 → ActorListError(unauthenticated)', async () => {
    const err = new Error('unauth')
    err.response = { status: 401, data: { status: 'error', error: 'unauthenticated', message: '未登录' } }
    const transport = async () => {
      throw err
    }
    await assert.rejects(
      () => fetchActors(transport, {}),
      (e) => e.code === 'unauthenticated' && e.httpStatus === 401
    )
  })

  test('transport 拒绝 422 → ActorListError(validation_failed)', async () => {
    const err = new Error('validation')
    err.response = { status: 422, data: { status: 'error', error: 'validation_failed', message: '参数错误' } }
    const transport = async () => {
      throw err
    }
    await assert.rejects(
      () => fetchActors(transport, { filters: { type_id: 'x' } }),
      (e) => e.code === 'validation_failed' && e.httpStatus === 422
    )
  })

  test('网络错误（无 response）→ ActorListError(httpStatus=0)', async () => {
    const transport = async () => {
      throw new Error('Network Error')
    }
    await assert.rejects(
      () => fetchActors(transport, {}),
      (e) => e instanceof ActorListError && e.httpStatus === 0
    )
  })
})

describe('toActorListError（错误映射）', () => {
  test('错误信封优先取 body.error 与 message', () => {
    const err = new Error('x')
    err.response = {
      status: 422,
      data: { status: 'error', error: 'validation_failed', message: 'page 必须是整数' }
    }
    const mapped = toActorListError(err)
    assert.equal(mapped.code, 'validation_failed')
    assert.equal(mapped.httpStatus, 422)
    assert.equal(mapped.message, 'page 必须是整数')
  })

  test('无错误信封 body 时按 HTTP 状态兜底映射', () => {
    const err = new Error('Forbidden')
    err.response = { status: 403, data: null }
    const mapped = toActorListError(err)
    assert.equal(mapped.code, 'forbidden')
    assert.equal(mapped.httpStatus, 403)
  })

  test('ActorListError 原样返回（幂等）', () => {
    const e = new ActorListError({ code: 'forbidden', httpStatus: 403 })
    assert.equal(toActorListError(e), e)
  })
})
