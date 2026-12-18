import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

// 对 index.vue 的真实 SFC 编译检查（无网络、无 .env）：解析 SFC、编译
// <script setup>、以 scoped 编译模板。锁定页面可独立编译，不等同整站构建。

const sfcPath = fileURLToPath(new URL('./index.vue', import.meta.url))
const source = readFileSync(sfcPath, 'utf8')

test('index.vue parses into a script-setup SFC', () => {
  const { descriptor, errors } = parse(source, { filename: 'index.vue' })
  assert.equal(errors.length, 0, `SFC parse errors: ${JSON.stringify(errors)}`)
  assert.ok(descriptor.scriptSetup, 'expected a <script setup> block')
})

test('index.vue <script setup> and template both compile', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })

  const script = compileScript(descriptor, { id: 'cms-collects-list' })
  assert.ok(script.content.length > 0, 'compiled script must not be empty')

  const tpl = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-collects-list',
    scoped: true
  })
  assert.equal(tpl.errors.length, 0, `template compile errors: ${JSON.stringify(tpl.errors)}`)
  assert.ok(tpl.code.length > 0, 'compiled template must not be empty')
})
