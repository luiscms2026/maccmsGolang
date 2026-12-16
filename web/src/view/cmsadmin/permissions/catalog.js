// CMS admin permissions catalog logic (pure, no requests, no Vue, no DOM).
//
// This module is the frontend mirror of GET /admin/permissions (01-admin.md A7,
// V06256): the permission-point catalog that feeds the admin edit page's
// checkbox tree. It normalizes the catalog payload, builds the el-tree shape
// (group → point), applies the check-strictly selection rules and the keyword
// filter, and classifies the page state. Everything is injectable — the catalog
// and the selected set are plain data — so the tree can be driven and tested
// without touching the network or a real store.

export const STATE = Object.freeze({
  LOADING: 'loading',
  ERROR: 'error',
  FORBIDDEN: 'forbidden',
  EMPTY: 'empty',
  READY: 'ready'
})

// groupKey prefixes group node keys so they can never collide with a point key
// like "vod.read" (el-tree node keys must be unique across the whole tree).
export const groupKey = (key) => `group:${key}`

const isNonEmptyString = (v) => typeof v === 'string' && v !== ''
const isNonNegativeInteger = (v) => Number.isInteger(v) && v >= 0

// normalizeCatalog unwraps and validates the GET /admin/permissions payload.
// It accepts either the GVA envelope {code, data, msg} or the bare catalog
// {total, groups}; a malformed payload throws so the page shows the error state
// instead of rendering fake data.
export function normalizeCatalog(payload) {
  const src =
    payload && typeof payload === 'object' && Array.isArray(payload.groups)
      ? payload
      : payload &&
          typeof payload === 'object' &&
          payload.data &&
          Array.isArray(payload.data.groups)
        ? payload.data
        : null
  if (!src) {
    throw new Error('permissions: malformed catalog payload')
  }
  if (!Array.isArray(src.groups)) {
    throw new Error('permissions: catalog groups must be an array')
  }
  const groups = []
  const seenGroups = new Set()
  const seenPoints = new Set()
  for (const g of src.groups) {
    if (
      !g ||
      !isNonEmptyString(g.key) ||
      !isNonEmptyString(g.name) ||
      !Array.isArray(g.points)
    ) {
      throw new Error('permissions: invalid group entry')
    }
    if (seenGroups.has(g.key)) {
      throw new Error('permissions: duplicate group key')
    }
    seenGroups.add(g.key)
    const points = []
    for (const p of g.points) {
      if (!p || !isNonEmptyString(p.point) || !isNonEmptyString(p.name)) {
        throw new Error('permissions: invalid point entry')
      }
      if (seenPoints.has(p.point)) {
        throw new Error('permissions: duplicate point key')
      }
      seenPoints.add(p.point)
      points.push({ point: p.point, name: p.name })
    }
    groups.push({ key: g.key, name: g.name, points })
  }
  const counted = groups.reduce((n, g) => n + g.points.length, 0)
  // Prefer the server's `total`, but fall back to the computed count so a
  // partial payload never yields `undefined` in the UI.
  const total = isNonNegativeInteger(src.total) ? src.total : counted
  return { total, groups }
}

// countPoints returns the sum of points across groups (used to cross-check the
// server's `total` field in tests).
export const countPoints = (groups) =>
  groups.reduce((n, g) => n + g.points.length, 0)

// pointKeys returns every point name in the catalog, in catalog order.
export const pointKeys = (groups) =>
  groups.flatMap((g) => g.points.map((p) => p.point))

// buildTree maps the catalog groups into the el-tree data shape:
// [{key, title, isGroup, children: [{key, title, point, name, isGroup:false}]}].
// Point titles are the localized name; the raw point code is carried as `point`
// so the node slot can render "name（point）".
export function buildTree(groups) {
  return groups.map((g) => ({
    key: groupKey(g.key),
    title: g.name,
    isGroup: true,
    children: g.points.map((p) => ({
      key: p.point,
      title: p.name,
      point: p.point,
      name: p.name,
      isGroup: false
    }))
  }))
}

// filterTree returns a filtered copy of the tree: points whose name or point
// code contains the keyword (case-insensitive) are kept, and groups with no
// matching point are dropped. An empty keyword returns the tree unchanged.
export function filterTree(tree, keyword) {
  const kw = (keyword || '').trim().toLowerCase()
  if (!kw) return tree
  return tree
    .map((group) => ({
      ...group,
      children: group.children.filter(
        (p) =>
          p.title.toLowerCase().includes(kw) || p.key.toLowerCase().includes(kw)
      )
    }))
    .filter((group) => group.children.length > 0)
}

// toggleKey applies the check-strictly selection rule: toggling a group toggles
// all its currently-visible children; toggling a leaf toggles only that leaf.
// Returns a new Set (the input set is not mutated).
export function toggleKey(selected, tree, key) {
  const next = new Set(selected)
  const group = tree.find((g) => g.key === key)
  const targets = group ? group.children.map((c) => c.key) : [key]
  const allOn = targets.length > 0 && targets.every((k) => next.has(k))
  for (const k of targets) {
    if (allOn) next.delete(k)
    else next.add(k)
  }
  return next
}

// computeChecked derives the {checked, halfChecked} key arrays from the
// self-maintained selection set. A group is checked when all its visible
// children are selected, half-checked when at least one (but not all) is.
export function computeChecked(tree, selected) {
  const checked = []
  const halfChecked = []
  for (const group of tree) {
    const hits = group.children.filter((c) => selected.has(c.key))
    if (hits.length > 0 && hits.length === group.children.length) {
      checked.push(group.key)
    } else if (hits.length > 0) {
      halfChecked.push(group.key)
    }
    for (const c of hits) checked.push(c.key)
  }
  return { checked, halfChecked }
}

// splitKnownUnknown separates an authority's granted points into those present
// in the catalog and those not (legacy/removed). Unknown points are preserved,
// never silently dropped — mirroring the v11 admin-ui behavior.
export function splitKnownUnknown(granted, groups) {
  const known = new Set(pointKeys(groups))
  const outKnown = []
  const outUnknown = []
  for (const code of granted || []) {
    if (code === '*') continue
    if (known.has(code)) outKnown.push(code)
    else outUnknown.push(code)
  }
  return { known: outKnown, unknown: outUnknown }
}

// classifyError maps a caught request error to a coarse UI state: 403 (or a 401
// surfaced without the global interceptor) → forbidden, anything else → error.
export function classifyError(error) {
  const status = error && error.response && error.response.status
  if (status === 403 || status === 401) return STATE.FORBIDDEN
  return STATE.ERROR
}

// resolveState picks the single UI state from the raw flags + catalog.
export function resolveState(loading, error, catalog) {
  if (loading) return STATE.LOADING
  if (error) return error === STATE.FORBIDDEN ? STATE.FORBIDDEN : STATE.ERROR
  if (
    !catalog ||
    catalog.groups.length === 0 ||
    countPoints(catalog.groups) === 0
  ) {
    return STATE.EMPTY
  }
  return STATE.READY
}
