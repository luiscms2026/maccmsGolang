import test from 'node:test'
import assert from 'node:assert/strict'

import {
  SECRET_MASK,
  FIELD_TYPE,
  maskForAdmin,
  buildPatch,
  validateValue
} from './formLogic.js'
import {
  payFields,
  PAY_SECRET_KEYS,
  PAY_DRIVERS,
  defaultsFor
} from './payFields.js'

// Synthetic only — no real credentials, no network, no store.
const field = (overrides) => ({
  name: 'k',
  label: '字段',
  type: FIELD_TYPE.STRING,
  default: '',
  ...overrides
})

test('SECRET_MASK is the fixed 8-char placeholder', () => {
  assert.equal(SECRET_MASK, '********')
  assert.equal(SECRET_MASK.length, 8)
})

test('pay scope has 40 fields and exactly the 8 documented secret keys', () => {
  assert.equal(payFields.length, 40)
  const secrets = payFields.filter((f) => f.secret).map((f) => f.name)
  assert.deepEqual(secrets, PAY_SECRET_KEYS)
  assert.equal(secrets.length, 8)
  assert.deepEqual(PAY_DRIVERS, ['alipay', 'weixin', 'codepay', 'epay', 'jeepay', 'zhapay'])
})

test('maskForAdmin masks non-empty secrets, keeps empty secrets and non-secrets', () => {
  const fields = [
    field({ name: 'a', secret: true }),
    field({ name: 'b', secret: true }),
    field({ name: 'c' })
  ]
  const out = maskForAdmin(
    { a: 'real-secret', b: '', c: 'plain-value' },
    fields
  )
  assert.equal(out.a, SECRET_MASK)
  assert.equal(out.b, '')
  assert.equal(out.c, 'plain-value')
})

test('maskForAdmin never leaks original secret value', () => {
  const fields = [field({ name: 'alipay_private_key', type: FIELD_TYPE.MULTILINE, secret: true, maxLen: 4096 })]
  const out = maskForAdmin({ alipay_private_key: '-----BEGIN PRIVATE KEY-----secret-----END-----' }, fields)
  assert.equal(out.alipay_private_key, SECRET_MASK)
  assert.ok(!out.alipay_private_key.includes('PRIVATE'))
})

test('buildPatch omits masked secret writes (no overwrite)', () => {
  const fields = [field({ name: 'secret', secret: true }), field({ name: 'host' })]
  const { patch, errors } = buildPatch({ secret: SECRET_MASK, host: 'h.example.test' }, fields)
  assert.equal(errors.length, 0)
  assert.deepEqual(patch, { host: 'h.example.test' })
  assert.ok(!('secret' in patch))
})

test('buildPatch omits empty secret writes (no clear)', () => {
  const fields = [field({ name: 'secret', secret: true })]
  const { patch, errors } = buildPatch({ secret: '' }, fields)
  assert.equal(errors.length, 0)
  assert.deepEqual(patch, {})
})

test('buildPatch submits a freshly typed secret (not mask/empty)', () => {
  const fields = [field({ name: 'secret', secret: true })]
  const { patch, errors } = buildPatch({ secret: 'fresh-value' }, fields)
  assert.equal(errors.length, 0)
  assert.deepEqual(patch, { secret: 'fresh-value' })
})

test('buildPatch treats absent keys as not submitted', () => {
  const fields = [field({ name: 'host' }), field({ name: 'from' })]
  const { patch, errors } = buildPatch({ host: 'h.example.test' }, fields)
  assert.equal(errors.length, 0)
  assert.deepEqual(patch, { host: 'h.example.test' })
})

test('validateValue rejects wrong types', () => {
  assert.ok(validateValue(field({ type: FIELD_TYPE.STRING }), 123))
  assert.ok(validateValue(field({ type: FIELD_TYPE.BOOL }), 'yes'))
  assert.ok(validateValue(field({ type: FIELD_TYPE.INT }), '3'))
  assert.ok(validateValue(field({ type: FIELD_TYPE.DECIMAL }), '1.5'))
  assert.equal(validateValue(field({ type: FIELD_TYPE.STRING }), 'ok'), null)
  assert.equal(validateValue(field({ type: FIELD_TYPE.BOOL }), true), null)
  assert.equal(validateValue(field({ type: FIELD_TYPE.INT }), 3), null)
  assert.equal(validateValue(field({ type: FIELD_TYPE.DECIMAL }), 1.5), null)
})

test('validateValue enforces enum, length and int/decimal range', () => {
  const e = field({ type: FIELD_TYPE.ENUM, enum: ['a', 'b'] })
  assert.equal(validateValue(e, 'a'), null)
  assert.ok(validateValue(e, 'c'))

  const s = field({ type: FIELD_TYPE.STRING, maxLen: 4 })
  assert.equal(validateValue(s, 'abcd'), null)
  assert.ok(validateValue(s, 'abcde'))

  const i = field({ type: FIELD_TYPE.INT, min: 0, max: 10 })
  assert.equal(validateValue(i, 10), null)
  assert.ok(validateValue(i, -1))
  assert.ok(validateValue(i, 11))
  assert.ok(validateValue(i, 1.5)) // fractional int rejected

  const d = field({ type: FIELD_TYPE.DECIMAL, min: 0 })
  assert.equal(validateValue(d, 0), null)
  assert.equal(validateValue(d, 10.5), null)
  assert.ok(validateValue(d, -0.01))
  assert.ok(validateValue(d, 1.234)) // server rejects >2 decimal places
  const dUnbounded = field({ type: FIELD_TYPE.DECIMAL })
  assert.ok(validateValue(dUnbounded, -1)) // decimal is always non-negative
})

test('validateValue mirrors server/v11 URL format and allows empty', () => {
  const u = field({ type: FIELD_TYPE.URL, maxLen: 255 })
  assert.equal(validateValue(u, ''), null)
  assert.equal(validateValue(u, 'https://pay.example.test/submit.php'), null)
  assert.equal(validateValue(u, 'http://localhost:8080/x'), null)
  // v11 URL_OR_EMPTY accepts single-slash internal paths and bare relative paths.
  assert.equal(validateValue(u, '/pay/card'), null)
  assert.equal(validateValue(u, 'upload/card.png'), null)
  assert.ok(validateValue(u, 'not a url'))
  assert.ok(validateValue(u, '-not-a-path'))
  assert.ok(validateValue(u, 'ftp://pay.example.test'))
  assert.ok(validateValue(u, 'javascript:alert(1)'))
  assert.ok(validateValue(u, 'data:text/html,x'))
  // Rejections shared with server isUrlOrEmptyField.
  assert.ok(validateValue(u, '//pay.example.test/x'))
  assert.ok(validateValue(u, '/\\pay.example.test\\x'))
  assert.ok(validateValue(u, 'https://pay.example.test/a/../b'))
  assert.ok(validateValue(u, 'https://pay.example.test/a b'))
})

test('default pay draft is fully valid (no errors)', () => {
  const draft = defaultsFor(payFields)
  const { patch, errors } = buildPatch(draft, payFields)
  assert.equal(errors.length, 0)
  // All non-secret defaults are submitted; secrets are empty so omitted.
  assert.equal(Object.keys(patch).length, payFields.filter((f) => !f.secret).length)
})

test('end-to-end: mask read -> unchanged save keeps secrets; edited field is only change', () => {
  // 1) Store has a real secret (synthetic).
  const stored = { ...defaultsFor(payFields), alipay_private_key: 'synthetic-pem' }
  // 2) Admin read masks it.
  const adminView = maskForAdmin(stored, payFields)
  assert.equal(adminView.alipay_private_key, SECRET_MASK)
  // 3) User edits only `enabled`, leaves secrets untouched.
  const draft = { ...adminView, enabled: false }
  const { patch, errors } = buildPatch(draft, payFields)
  assert.equal(errors.length, 0)
  // Secret mask is omitted, so the stored value survives on the server.
  assert.ok(!('alipay_private_key' in patch))
  for (const k of PAY_SECRET_KEYS) assert.ok(!(k in patch))
  // The flipped switch is submitted together with every non-secret field
  // (v11 submits the whole editable set; the store upserts idempotently).
  assert.equal(patch.enabled, false)
  assert.equal(Object.keys(patch).length, payFields.length - PAY_SECRET_KEYS.length)
})
