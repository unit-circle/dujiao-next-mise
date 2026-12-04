import { userApi } from './client'

export interface SmsLease {
  id: string
  phone: string
  status: string
  sms_code: string
  expires_at?: string | null
  can_change: boolean
  can_release: boolean
  pending_action?: string
  quota_charged: boolean | null
  error?: string
  retry_after_seconds?: number
  created_at?: string
}

export interface SmsAccount {
  enabled: boolean
  available_uses: number
  reserved_uses: number
  total_uses: number
  charged_uses: number
  frozen_uses?: number
  refunded_uses?: number
  leases: SmsLease[]
}

export interface SmsProduct {
  id: number
  slug: string
  title: string | Record<string, string>
  images?: string[]
  available_uses?: number
  available_quantity?: number
  capacity_ready?: boolean
  price_amount: string
  uses: number
  mode: 'direct' | 'card'
  enabled: boolean
}

export const smsReceiveAPI = {
  me: () => userApi.get('/sms-receive/me'),
  products: () => userApi.get('/sms-receive/products'),
  redeem: (code: string) => userApi.post('/sms-receive/redeem', { code }),
  claim: (id: number) => userApi.post(`/sms-receive/orders/${id}/claim`, {}),
  create: (key: string) => userApi.post('/sms-receive/leases', {}, { headers: { 'Idempotency-Key': key } }),
  refresh: (id: string) => userApi.post(`/sms-receive/leases/${encodeURIComponent(id)}/refresh`, {}),
  change: (id: string, key: string) => userApi.post(`/sms-receive/leases/${encodeURIComponent(id)}/change`, {}, { headers: { 'Idempotency-Key': key } }),
  release: (id: string, key: string) => userApi.post(`/sms-receive/leases/${encodeURIComponent(id)}/release`, {}, { headers: { 'Idempotency-Key': key } }),
}
