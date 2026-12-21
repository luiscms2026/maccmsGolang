import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

// Real SFC compile check for index.vue (no network, no .env): parse the SFC,
// compile its <script setup>, and compile its template with the scoped flag.
// This pins that the page stays compilable independently of a full vite build.

const sfcPath = fileURLToPath(new URL('./index.vue', import.meta.url))
const source = readFileSync(sfcPath, 'utf8')

test('index.vue parses into a script-setup SFC', () => {
  const { descriptor, errors } = parse(source, { filename: 'index.vue' })
  assert.equal(errors.length, 0, `SFC parse errors: ${JSON.stringify(errors)}`)
  assert.ok(descriptor.scriptSetup, 'expected a <script setup> block')
})

test('index.vue <script setup> and template both compile', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })

  const script = compileScript(descriptor, { id: 'cms-actor-list' })
  assert.ok(script.content.length > 0, 'compiled script must not be empty')

  const tpl = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-actor-list',
    scoped: true
  })
  assert.equal(tpl.errors.length, 0, `template compile errors: ${JSON.stringify(tpl.errors)}`)
  assert.ok(tpl.code.length > 0, 'compiled template must not be empty')
})

test('index.vue 引用本地纯逻辑模块（交互可注入测试）', () => {
  assert.ok(source.includes("from './api.js'"))
  assert.ok(source.includes("from './listLogic.js'"))
  assert.ok(source.includes("from './formLogic.js'"))
})
