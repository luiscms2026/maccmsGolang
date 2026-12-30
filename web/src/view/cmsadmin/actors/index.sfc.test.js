import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { parse, compileScript, compileTemplate } from '@vue/compiler-sfc'
import { reactive } from 'vue'
import { changedI18n } from '../../../components/cmsadmin/contentI18n.js'
import { buildPayload, fromDetail } from './formLogic.js'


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

async function editor(type, original) {
  const file = new URL('../../../components/cmsadmin/ContentI18nPane.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: 'ContentI18nPane.vue' })
  const script = compileScript(descriptor, { id: 'pane' })
  const template = compileTemplate({ source: descriptor.template.content, filename: file.pathname, id: 'pane' })
  assert.deepEqual(template.errors, [])
  const code = script.content.replaceAll(/(['"])vue\1/g, JSON.stringify(import.meta.resolve('vue')))
    .replace('./contentI18n.js', new URL('contentI18n.js', file).href)
  const { default: pane } = await import('data:text/javascript,' + encodeURIComponent(code))
  const props = reactive({ type, original, modelValue: original, enabled: ['zh-Hans', 'en', 'fr'], defaultLang: 'zh-Hans' })
  const setup = pane.setup(props, {
    expose() {},
    emit(event, value) {
      assert.equal(event, 'update:modelValue')
      props.modelValue = value
    }
  })
  return { props, ...setup }
}

test('演员页签仅替换改动的语种，清空、删除与还原互不混淆', async () => {
  const original = { en: { name: 'Example', alias: 'Other' }, fr: { name: 'Exemple' } }
  const pane = await editor('actor', original)
  const payload = () => buildPayload(fromDetail({ i18n: pane.props.modelValue }), { originalI18n: original }).i18n
  assert.deepEqual(pane.langs.value, ['en', 'fr'])
  assert.equal(payload(), undefined)
  pane.setField('name', 'New')
  assert.equal(payload().en.alias, 'Other')
  assert.equal(payload().fr, undefined)
  pane.active.value = 'fr'
  pane.replace(null)
  assert.equal(payload().fr, null)
  pane.reset()
  assert.equal(payload().fr, undefined)
  pane.setField('name', '')
  assert.equal(payload().fr.name, '')
  assert.equal(original.fr.name, 'Exemple')
})

test('文章分页独立编辑，移除末页不提交空 pages 或拼接正文', async () => {
  const pane = await editor('art', {})
  const changes = () => changedI18n('art', {}, pane.props.modelValue)
  pane.addPage()
  pane.addPage()
  pane.setPage(1, 'content', '<p>第二页</p>')
  pane.removePage(0)
  assert.deepEqual(changes().en.pages, [{ title: '', note: '', content: '<p>第二页</p>' }])
  pane.setField('name', 'Title')
  pane.removePage(0)
  assert.equal(changes().en.pages, undefined)
  assert.equal(changes().en.content, undefined)
})
