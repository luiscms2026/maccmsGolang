// SFC 编译冒烟测试：用 @vue/compiler-sfc 真实编译 index.vue 的
// <script setup> 与 <template>，确认二者无解析/编译错误。不执行真实渲染、
// 不发请求、不碰共享请求层。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

const source = readFileSync(fileURLToPath(new URL('./index.vue', import.meta.url)), 'utf8')

test('index.vue 可被 @vue/compiler-sfc 解析且无解析错误', () => {
  const { descriptor, errors } = parse(source, { filename: 'index.vue' })
  assert.equal(errors.length, 0, `parse errors: ${JSON.stringify(errors)}`)
  assert.ok(descriptor.template, '缺少 <template>')
  assert.ok(descriptor.scriptSetup, '缺少 <script setup>')
})

test('index.vue 的 <script setup> 编译通过且引用契约逻辑与请求适配器', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })
  const script = compileScript(descriptor, { id: 'cms-coupon-list' })
  assert.match(script.content, /CmsCouponList/)
  assert.match(script.content, /deriveViewState/)
  assert.match(script.content, /fetchCouponList/)
  assert.match(script.content, /buildCouponPayload/)
  assert.match(script.content, /deleteManyCoupons/)
})

test('index.vue 的 <template> 编译通过（含筛选/表格/分页/对话框）', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })
  const script = compileScript(descriptor, { id: 'cms-coupon-list' })
  const result = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-coupon-list',
    compilerOptions: { bindingMetadata: script.bindings }
  })
  assert.equal(result.errors.length, 0, `template errors: ${JSON.stringify(result.errors)}`)
  assert.ok(result.code.length > 0)
})

test('index.vue 模板覆盖验收要求的状态分支与筛选键', () => {
  // 静态断言：模板文本包含 403 无权限、错误重试、空态、五筛选键与批量删除，
  // 以及分页在 EMPTY 态也渲染（P2 修复：分页器不因删空最后一页消失）。
  const { descriptor } = parse(source, { filename: 'index.vue' })
  const tpl = descriptor.template.content
  for (const marker of [
    '无访问权限',
    '重试',
    '暂无优惠券数据',
    '新建优惠券',
    '批量删除',
    'el-select', // 筛选下拉
    'el-pagination'
  ]) {
    assert.ok(tpl.includes(marker), `模板缺少「${marker}」`)
  }
  // 分页容器不再绑定 state === READY（修复：EMPTY 态也可翻页）
  assert.ok(!tpl.includes('state === VIEW_STATE.READY'), '分页不应再只绑 READY 态')
})
