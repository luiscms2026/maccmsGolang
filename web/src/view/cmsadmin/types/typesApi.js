// Local request adapter for GET /admin/types (D03 V07945). This is the single
// place the page talks to the network: it forwards the query through the
// existing shared request layer (@/utils/request) and maps the response/failure
// to the normalized { ok, items } | { ok: false, error } shape defined in
// typesLogic.js. No fake data — it only forwards what the server returns.
//
// Menu mounting and the server-side route stay with the integrator; the URL
// here matches the v11 path (/admin/types) under the GVA API base.

import service from '@/utils/request'
import {
  normalizeTreeEnvelope,
  classifyHttpError,
  normalizeMid,
  ERROR_KIND
} from './typesLogic.js'

// fetchTypes issues the tree query. `mid` may be null (all) or an ALLOWED_MID
// value; the value is re-normalized defensively and an invalid mid is refused
// without a network call instead of being guessed.
export async function fetchTypes({ mid = null } = {}) {
  const { value, valid } = normalizeMid(mid)
  if (!valid) {
    return {
      ok: false,
      error: {
        kind: ERROR_KIND.VALIDATION,
        code: 'validation_failed',
        message: '查询参数不合法'
      }
    }
  }
  try {
    const envelope = await service({
      url: '/admin/types',
      method: 'get',
      params: value === null ? {} : { mid: value },
      // The page renders its own loading state; keep the global overlay quiet.
      donNotShowLoading: true
    })
    return normalizeTreeEnvelope(envelope)
  } catch (err) {
    return classifyHttpError(err)
  }
}
