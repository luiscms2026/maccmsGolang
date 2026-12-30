// Local request adapter for GET/POST/DELETE /admin/cards (v11
// app/admin/controller/Card.php + CardService). Kept inside the cards
// directory because only this page owns the /admin/cards contract; menu/router
// wiring stays with the integrator.

import service from '@/utils/request'
import { parseListResponse, parseMutationResponse, parseHttpError } from './cardsLogic.js'

// fetchCardsList(query) → Promise<normalized list result>
export async function fetchCardsList(query) {
  try {
    const res = await service({
      url: '/admin/cards',
      method: 'get',
      params: query,
      donNotShowLoading: true
    })
    return parseListResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// batchCreateCards(body) → Promise<normalized mutation result>
export async function batchCreateCards(body) {
  try {
    const res = await service({
      url: '/admin/cards/batch',
      method: 'post',
      data: body,
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}

// deleteCards(ids) → Promise<normalized mutation result>
// ids===null 表示删除全部（all:true + 确认串）。
const DELETE_ALL_CONFIRM = 'DELETE_ALL_CARDS'

export async function deleteCards(ids) {
  try {
    const res = await service({
      url: '/admin/cards',
      method: 'delete',
      data: ids === null ? { all: true, confirm: DELETE_ALL_CONFIRM } : { ids },
      donNotShowLoading: true
    })
    return parseMutationResponse(res, res && res.status ? res.status : 200)
  } catch (err) {
    return parseHttpError(err)
  }
}
