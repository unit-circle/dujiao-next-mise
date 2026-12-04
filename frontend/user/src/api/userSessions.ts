import { userApi } from './client'

export interface UserSession {
  id: string
  current: boolean
  device_label: string
  auth_method: string
  created_at: string
  last_seen_at: string
  authenticated_at: string | null
  expires_at: string
  ip_address: string
  user_agent: string
}

export const userSessionsAPI = {
  list: () => userApi.get('/me/sessions', { silentBusinessError: true }),
  revoke: (id: string) => userApi.delete(`/me/sessions/${encodeURIComponent(id)}`, { silentBusinessError: true }),
  revokeAll: () => userApi.post('/me/sessions/revoke-all', {}, { silentBusinessError: true }),
}
