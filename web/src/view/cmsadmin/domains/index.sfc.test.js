import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate, compileStyle } from '@vue/compiler-sfc'

// Real SFC compile check for index.vue (no network, no .env): parse the SFC,
// compile its <script setup>, compile its template with the scoped flag, and
// compile its styles. This pins that the page stays compilable independently
// of a full vite build.

const sfcPath = fileURLToPath(new URL('./index.vue', import.meta.url))
const source = readFileSync(sfcPath, 'utf8')

test('index.vue parses into a script-setup SFC', () => {
  const { descriptor, errors } = parse(source, { filename: 'index.vue' })
  assert.equal(errors.length, 0, `SFC parse errors: ${JSON.stringify(errors)}`)
  assert.ok(descriptor.scriptSetup, 'expected a <script setup> block')
  assert.ok(descriptor.template, 'expected a <template> block')
})

test('index.vue <script setup> and template both compile', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })

  const script = compileScript(descriptor, { id: 'cms-domains-list' })
  assert.ok(script.content.length > 0, 'compiled script must not be empty')

  const tpl = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-domains-list',
    scoped: true
  })
  assert.equal(tpl.errors.length, 0, `template compile errors: ${JSON.stringify(tpl.errors)}`)
  assert.ok(tpl.code.length > 0, 'compiled template must not be empty')
})

test('index.vue <style> block compiles', () => {
  const { descriptor } = parse(source, { filename: 'index.vue' })
  assert.equal(descriptor.styles.length, 1, 'expected one scoped style block')
  const style = compileStyle({
    source: descriptor.styles[0].content,
    filename: 'index.vue',
    id: 'cms-domains-list',
    scoped: true
  })
  assert.equal(style.errors.length, 0, `style compile errors: ${JSON.stringify(style.errors)}`)
  assert.ok(style.code.length > 0, 'compiled style must not be empty')
})
