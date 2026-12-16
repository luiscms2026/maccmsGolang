import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

const __dirname = dirname(fileURLToPath(import.meta.url))

// Compiles index.vue with the same compiler the Vite build uses, so a broken
// <script setup> or template fails here instead of at build time. This runs
// under `node --test` in the isolated container (network none, deps copied).
test('index.vue compiles as an SFC (script setup + template)', () => {
  const file = join(__dirname, 'index.vue')
  const source = readFileSync(file, 'utf8')

  const { descriptor, errors } = parse(source, { filename: file })
  assert.deepEqual(errors, [], `parse errors: ${JSON.stringify(errors)}`)

  const script = compileScript(descriptor, { id: file })
  assert.ok(script.content.length > 0, 'script setup must compile to content')

  const tmpl = compileTemplate({
    source: descriptor.template.content,
    filename: file,
    id: file,
    compilerOptions: { bindingMetadata: script.bindings }
  })
  assert.deepEqual(tmpl.errors, [], `template errors: ${JSON.stringify(tmpl.errors)}`)
  assert.ok(tmpl.code.length > 0, 'template must compile to render code')
})

// The page must render the contract's checkbox tree (issue #833 勾选树) and the
// four required states (loading/empty/error/forbidden), without faking data.
test('index.vue renders the checkbox tree and the four UI states', () => {
  const file = join(__dirname, 'index.vue')
  const source = readFileSync(file, 'utf8')
  const template = parse(source, { filename: file }).descriptor.template.content

  assert.match(template, /el-tree/)
  assert.match(template, /show-checkbox/)
  assert.match(template, /check-strictly/)
  assert.match(template, /STATE\.LOADING/)
  assert.match(template, /STATE\.EMPTY/)
  assert.match(template, /STATE\.ERROR/)
  assert.match(template, /STATE\.FORBIDDEN/)
  assert.match(template, /permissions-search/)
  assert.match(template, /permissions-tree/)
})

// Regression lock for the checkbox-tree sync bug (early-12 review P1):
// el-tree has no reactive `checked-keys` prop, so the visible checked state must
// be driven by a ref + setCheckedKeys (and setChecked('half') for half-checked
// groups), never by a `:checked-keys` binding. Asserted on the raw source so the
// compiler-sfc parse cache (keyed by source+options, mutated by compileScript)
// cannot leak state between tests.
test('index.vue syncs the tree checked state via setCheckedKeys, not checked-keys', () => {
  const file = join(__dirname, 'index.vue')
  const source = readFileSync(file, 'utf8')

  assert.doesNotMatch(source, /:checked-keys\s*=/)
  assert.match(source, /ref="treeRef"/)
  assert.match(source, /setCheckedKeys\(checked\)/)
  assert.match(source, /setChecked\('half'/, 'half-checked groups must be applied')
})
