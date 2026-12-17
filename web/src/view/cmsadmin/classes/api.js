// Local request adapter for GET /admin/classes (D03 V10098). This is the single
// place the page talks to the network: it forwards the query through the
// existing shared request layer (@/utils/request) and maps the response/failure
// to the normalized { ok, items, pagination } | { ok: false, error } shape
// defined in listLogic.js. No fake data — it only forwards what the server
// returns.
//
// Menu mounting and the server-side route stay with the integrator; the URL
// here matches the v11 path (/admin/classes) under the GVA API base.

import service from '@/utils/request'
import { buildQuery, normalizePageEnvelope, classifyHttpError, ERROR_KIND } from './listLogic.js'

// fetchClasses issues one page of the extended-class dictionary. `mid` may be
// null (all modules) or an ALLOWED_MID value; an invalid mid/page/per_page is
// refused without a network call instead of being guessed.
export async function fetchClasses({ page = 1, perPage = 20, mid = null } = {}) {
  const { params, errors } = buildQuery({ page, perPage, mid })
  if (errors.length) {
    return {
      ok: false,
      error: {
        kind: ERROR_KIND.VALIDATION,
        code: 'validation_failed',
        message: errors[0].message
      }
    }
  }
  try {
    const envelope = await service({
      url: '/admin/classes',
      method: 'get',
      params,
      // The page renders its own loading state; keep the global overlay quiet.
      donNotShowLoading: true
    })
    return normalizePageEnvelope(envelope)
  } catch (err) {
    return classifyHttpError(err)
  }
}
