import service from '@/utils/request'

export async function adminRequest(path, method = 'get', data, params) {
  const result = await service({ url: `/admin/${path}`, method, data, params })
  if (result?.code !== 0) throw new Error(result?.msg || '请求失败')
  return result.data
}
