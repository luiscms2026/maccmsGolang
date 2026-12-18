import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'

// Real SFC compile check for index.vue (no network, no .env): parse the SFC,
// compile its <script setup>, and compile its template with the scoped flag.
// This pins that the member detail/action page stays compilable independently
// of a full vite build. It also pins the P1 regression guard structurally: the
// edit form must not bind any write-only field (portrait/question/answer).

const sfcPath = fileURLToPath(new URL('./index.vue', import.meta.url))
const source = readFileSync(sfcPath, 'utf8')
const { descriptor, errors } = parse(source, { filename: 'index.vue' })

test('index.vue parses into a script-setup SFC', () => {
  assert.equal(errors.length, 0, `SFC parse errors: ${JSON.stringify(errors)}`)
  assert.ok(descriptor.scriptSetup, 'expected a <script setup> block')
})

test('index.vue <script setup> and template both compile', () => {
  const script = compileScript(descriptor, { id: 'cms-user-manage' })
  assert.ok(script.content.length > 0, 'compiled script must not be empty')

  const tpl = compileTemplate({
    source: descriptor.template.content,
    filename: 'index.vue',
    id: 'cms-user-manage',
    scoped: true
  })
  assert.equal(tpl.errors.length, 0, `template compile errors: ${JSON.stringify(tpl.errors)}`)
  assert.ok(tpl.code.length > 0, 'compiled template must not be empty')
})

test('edit form never binds write-only portrait/question/answer (P1 guard)', () => {
  const tpl = descriptor.template.content
  assert.equal(/v-model="editForm\.portrait"/.test(tpl), false, 'portrait must not be an editable field')
  assert.equal(/v-model="editForm\.question"/.test(tpl), false, 'question must not be an editable field')
  assert.equal(/v-model="editForm\.answer"/.test(tpl), false, 'answer must not be an editable field')
})
