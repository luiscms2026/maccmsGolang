import test from 'node:test'
import assert from 'node:assert/strict'

import {
  STATE,
  groupKey,
  normalizeCatalog,
  countPoints,
  pointKeys,
  buildTree,
  filterTree,
  toggleKey,
  computeChecked,
  splitKnownUnknown,
  classifyError,
  resolveState
} from './catalog.js'

// Synthetic only — no real credentials, no network, no store.
const fixtureCatalog = () => ({
  total: 4,
  groups: [
    {
      key: 'admin',
      name: '管理员',
      points: [
        { point: 'admin.read', name: '管理员 · 查看' },
        { point: 'admin.update', name: '管理员 · 编辑' }
      ]
    },
    {
      key: 'config',
      name: '系统配置',
      points: [
        { point: 'config.read', name: '配置 · 查看' },
        { point: 'config.update', name: '配置 · 编辑' }
      ]
    }
  ]
})

test('groupKey prefixes group nodes so they never collide with point keys', () => {
  assert.equal(groupKey('admin'), 'group:admin')
  assert.notEqual(groupKey('admin'), 'admin.read')
})

test('normalizeCatalog accepts the bare catalog {total, groups}', () => {
  const out = normalizeCatalog(fixtureCatalog())
  assert.equal(out.total, 4)
  assert.equal(out.groups.length, 2)
  assert.equal(out.groups[0].key, 'admin')
  assert.equal(out.groups[0].points[0].point, 'admin.read')
})

test('normalizeCatalog unwraps the GVA envelope {code, data, msg}', () => {
  const out = normalizeCatalog({
    code: 0,
    data: fixtureCatalog(),
    msg: '成功'
  })
  assert.equal(out.total, 4)
  assert.equal(out.groups.length, 2)
})

test('normalizeCatalog falls back to the computed total when missing', () => {
  const { groups } = fixtureCatalog()
  const out = normalizeCatalog({ groups })
  assert.equal(out.total, 4)
})

test('normalizeCatalog rejects malformed payloads instead of rendering fake data', () => {
  assert.throws(() => normalizeCatalog(null), /malformed/)
  assert.throws(() => normalizeCatalog({ total: 1 }), /malformed/)
  assert.throws(() => normalizeCatalog({ groups: 'x' }), /malformed/)
  assert.throws(
    () => normalizeCatalog({ total: 0, groups: [{ name: '缺 key', points: [] }] }),
    /invalid group/
  )
  assert.throws(
    () =>
      normalizeCatalog({
        total: 0,
        groups: [{ key: 'a', name: 'A', points: [{ name: '缺 point' }] }]
      }),
    /invalid point/
  )
  assert.throws(
    () =>
      normalizeCatalog({
        total: 0,
        groups: [
          { key: 'a', name: 'A', points: [] },
          { key: 'a', name: '重复组', points: [] }
        ]
      }),
    /duplicate group/
  )
  assert.throws(
    () =>
      normalizeCatalog({
        total: 0,
        groups: [
          { key: 'a', name: 'A', points: [{ point: 'admin.read', name: 'x' }] },
          { key: 'b', name: 'B', points: [{ point: 'admin.read', name: '重复点' }] }
        ]
      }),
    /duplicate point/
  )
})

test('countPoints and pointKeys summarize the catalog', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  assert.equal(countPoints(groups), 4)
  assert.deepEqual(pointKeys(groups), [
    'admin.read',
    'admin.update',
    'config.read',
    'config.update'
  ])
})

test('buildTree maps groups to tree nodes with prefixed group keys and point codes', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)
  assert.equal(tree.length, 2)
  assert.equal(tree[0].key, 'group:admin')
  assert.equal(tree[0].isGroup, true)
  assert.equal(tree[0].title, '管理员')
  assert.equal(tree[0].children.length, 2)
  assert.equal(tree[0].children[0].key, 'admin.read')
  assert.equal(tree[0].children[0].point, 'admin.read')
  assert.equal(tree[0].children[0].isGroup, false)
})

test('filterTree matches by name or point code, case-insensitively, and drops empty groups', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)

  // Empty keyword returns the full tree unchanged.
  assert.equal(filterTree(tree, '').length, 2)
  assert.equal(filterTree(tree, '   ').length, 2)

  // By localized name.
  const byName = filterTree(tree, '编辑')
  assert.equal(byName.length, 2)
  assert.equal(byName[0].children.length, 1)
  assert.equal(byName[0].children[0].point, 'admin.update')

  // By raw point code.
  const byCode = filterTree(tree, 'config.')
  assert.equal(byCode.length, 1)
  assert.equal(byCode[0].key, 'group:config')
  assert.equal(byCode[0].children.length, 2)

  // Case-insensitive.
  assert.equal(filterTree(tree, 'ADMIN.READ').length, 1)
  assert.equal(filterTree(tree, 'ADMIN.READ')[0].children.length, 1)

  // No match drops all groups.
  assert.equal(filterTree(tree, '不存在的权限点').length, 0)
})

test('toggleKey toggles a single leaf without mutating the input set', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)
  const before = new Set()

  const added = toggleKey(before, tree, 'admin.read')
  assert.deepEqual([...added], ['admin.read'])
  assert.equal(before.size, 0, 'input set must not be mutated')

  const removed = toggleKey(added, tree, 'admin.read')
  assert.equal(removed.size, 0)
})

test('toggleKey toggles a group across all its visible children', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)

  const on = toggleKey(new Set(), tree, 'group:admin')
  assert.deepEqual([...on].sort(), ['admin.read', 'admin.update'])

  const off = toggleKey(on, tree, 'group:admin')
  assert.equal(off.size, 0)
})

test('computeChecked reports checked groups, leaves and half-checked groups', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)

  const none = computeChecked(tree, new Set())
  assert.deepEqual(none, { checked: [], halfChecked: [] })

  const partial = computeChecked(tree, new Set(['admin.read']))
  assert.deepEqual(partial.checked, ['admin.read'])
  assert.deepEqual(partial.halfChecked, ['group:admin'])

  const full = computeChecked(
    tree,
    new Set(['admin.read', 'admin.update'])
  )
  assert.deepEqual(full.checked.sort(), ['admin.read', 'admin.update', 'group:admin'])
  assert.deepEqual(full.halfChecked, [])
})

test('splitKnownUnknown keeps legacy points instead of silently dropping them', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const { known, unknown } = splitKnownUnknown(
    ['*', 'admin.read', 'vod.read', 'admin.update'],
    groups
  )
  assert.deepEqual(known, ['admin.read', 'admin.update'])
  assert.deepEqual(unknown, ['vod.read'])
})

test('classifyError maps 401/403 to forbidden and everything else to error', () => {
  assert.equal(classifyError({ response: { status: 403 } }), STATE.FORBIDDEN)
  assert.equal(classifyError({ response: { status: 401 } }), STATE.FORBIDDEN)
  assert.equal(classifyError({ response: { status: 500 } }), STATE.ERROR)
  assert.equal(classifyError({ response: { status: 422 } }), STATE.ERROR)
  assert.equal(classifyError(new Error('network down')), STATE.ERROR)
})

test('resolveState picks the single UI state with correct precedence', () => {
  const cat = normalizeCatalog(fixtureCatalog())
  const emptyCat = { total: 0, groups: [] }

  assert.equal(resolveState(true, null, null), STATE.LOADING)
  assert.equal(resolveState(false, STATE.FORBIDDEN, null), STATE.FORBIDDEN)
  assert.equal(resolveState(false, STATE.ERROR, null), STATE.ERROR)
  assert.equal(resolveState(false, null, emptyCat), STATE.EMPTY)
  assert.equal(resolveState(false, null, null), STATE.EMPTY)
  assert.equal(resolveState(false, null, cat), STATE.READY)
})

test('end-to-end: filter → toggle group → compute checked stays consistent', () => {
  const { groups } = normalizeCatalog(fixtureCatalog())
  const tree = buildTree(groups)

  // Filter to only config points, then toggle the config group: only the
  // visible config points are affected, admin selection is untouched.
  const filtered = filterTree(tree, 'config')
  let selected = new Set(['admin.read'])
  selected = toggleKey(selected, filtered, 'group:config')
  assert.deepEqual(
    [...selected].sort(),
    ['admin.read', 'config.read', 'config.update']
  )
  const { checked, halfChecked } = computeChecked(filtered, selected)
  assert.deepEqual(checked.sort(), ['config.read', 'config.update', 'group:config'])
  assert.deepEqual(halfChecked, [])
})
