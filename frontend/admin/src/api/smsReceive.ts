import { api } from './client'

export interface SmsSettings {
  capacity?: { available_uses: number; held_uses: number; committed_uses: number; provider_remaining: number; provider_available: number; provider_reserved: number; synced_at: string; ready: boolean; blocked_reason: string }
  enabled: boolean
  api_key_set: boolean
  cost_per_use: string
  upstream_base: string
}
export interface SmsProduct {
  id: number
  sku_id: number
  title: string | Record<string, string>
  slug: string
  price_amount: string
  cost_per_use: string
  uses: number
  mode: 'direct' | 'card'
  enabled: boolean
  category_id: number
}
export interface SmsProductInput {
  title: string
  category_id: number
  price_amount: string
  uses: number
  mode: 'direct' | 'card'
  enabled: boolean
}
export interface SmsCard {
  id: number
  name: string
  code?: string
  code_masked: string
  uses: number
  status: string
  total_uses?: number
  available_uses?: number
  charged_uses?: number
  reserved_uses?: number
  voided_uses?: number
  frozen_uses?: number
  refunded_uses?: number
  can_void?: boolean
  void_reason?: string
  order_id?: number
  redeemed_user_id?: number
  expires_at?: string | null
  created_at: string
}
export interface SmsLease {
  id: string
  user_id?: number
  phone: string
  status: string
  quota_charged: boolean | null
  pending_action: string
  error?: string
  expires_at?: string | null
  created_at?: string
}
export const smsReceiveAdminAPI = {
 poolCheck: (id: string) => api.post(`/admin/sms-receive/numbers/${encodeURIComponent(id)}/check`, {}),
 poolOrders: (params: Record<string, unknown>) => api.get('/admin/sms-receive/numbers', { params }),
	poolSettings: () => api.get('/admin/sms-receive/smspool/settings'),
	savePoolSettings: (input: { enabled?: boolean; api_key?: string; exchange_rate: string; markup_cny: string }) => api.put('/admin/sms-receive/smspool/settings', input),
	poolBalance: () => api.post('/admin/sms-receive/smspool/test', {}),
	poolPrices: () => api.get('/admin/sms-receive/smspool/prices'),
  settings: () => api.get('/admin/sms-receive/settings'),
  saveSettings: (input: { enabled: boolean; api_key?: string; cost_per_use: string; clear_api_key?: boolean }) => api.put('/admin/sms-receive/settings', input),
  test: () => api.post('/admin/sms-receive/test', {}),
  products: () => api.get('/admin/sms-receive/products'),
  createProduct: (input: SmsProductInput) => api.post('/admin/sms-receive/products', input),
  updateProduct: (id: number, input: SmsProductInput) => api.put(`/admin/sms-receive/products/${id}`, input),
  cards: (page: number) => api.get('/admin/sms-receive/cards', { params: { page, page_size: 20 } }),
  generateCards: (input: { name: string; uses: number; quantity: number; expires_at?: string }) => api.post('/admin/sms-receive/cards', input),
  revealCard: (id: number) => api.post(`/admin/sms-receive/cards/${id}/reveal`, {}),
  voidCard: (id: number) => api.post(`/admin/sms-receive/cards/${id}/void`, {}),
  leases: (page: number) => api.get('/admin/sms-receive/leases', { params: { page, page_size: 20 } }),
  revoke: (id: number) => api.post(`/admin/sms-receive/orders/${id}/revoke`, {}),
}
