import { api, userApi } from './client'

const quiet = { silentBusinessError: true }
export const passkeyAPI = {
  loginOptions: (remember_me: boolean) => api.post('/auth/passkeys/login/options', { remember_me }, quiet),
  loginVerify: (ceremony_id: string, credential: unknown) => api.post('/auth/passkeys/login/verify', { ceremony_id, credential }, quiet),
  list: () => userApi.get('/me/passkeys', quiet),
  registerOptions: (name: string) => userApi.post('/me/passkeys/register/options', { name }, quiet),
  registerVerify: (ceremony_id: string, credential: unknown) => userApi.post('/me/passkeys/register/verify', { ceremony_id, credential }, quiet),
  rename: (id: string, name: string) => userApi.patch(`/me/passkeys/${encodeURIComponent(id)}`, { name }, quiet),
  remove: (id: string) => userApi.delete(`/me/passkeys/${encodeURIComponent(id)}`, quiet),
}
