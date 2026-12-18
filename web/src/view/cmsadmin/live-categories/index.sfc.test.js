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

test('index.vue 的 <script setup> 编译通过且导出组件名', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })
  const script = compileScript(descriptor, { id: 'cms-live-category-list' })
  assert.match(script.content, /CmsLiveCategoryList/)
  // 引用了请求适配器与纯逻辑模块
  assert.match(script.content, /fetchCategoryList/)
  assert.match(script.content, /createCategory/)
  assert.match(script.content, /updateCategory/)
  assert.match(script.content, /deleteCategory/)
  assert.match(script.content, /buildCategoryPayload/)
})

test('index.vue 的 <template> 编译通过', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })
  const script = compileScript(descriptor, { id: 'cms-live-category-list' })
  const result = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-live-category-list',
    compilerOptions: { bindingMetadata: script.bindings }
  })
  assert.equal(result.errors.length, 0, `template errors: ${JSON.stringify(result.errors)}`)
  assert.ok(result.code.length > 0)
})
