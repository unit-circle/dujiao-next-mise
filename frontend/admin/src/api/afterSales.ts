import { api } from './client'
export interface AfterSaleCase {
  id: number; order_id: number; order_no: string; kind: string; status: string; wallet_user_id?: number; parent_order_no?: string
  requested_amount: string; approved_amount: string; currency: string; uses: number; total_uses: number
  reason: string; admin_note: string; upstream_status: string; provider_order_id?: string; procurement_id?: number
  created_at: string; updated_at: string; cash_status: string; cash_amount: string
  cash_channel: string; cash_recipient: string; payout_reference: string
}
export const afterSalesAdminAPI = {
  list: (params: Record<string, any>) => api.get('/admin/aftersales/requests', { params }),
  detail: (id: number) => api.get(`/admin/aftersales/requests/${id}`),
  review: (id: number, action: 'approve' | 'reject' | 'refresh_upstream', note: string) => api.post(`/admin/aftersales/requests/${id}/review`, { action, note }),
  cash: (id: number, value: { action: 'freeze' | 'paid' | 'cancel'; channel: string; recipient: string; payout_reference: string; note: string }) => api.post(`/admin/aftersales/requests/${id}/cash-refund`, value),
}
