import { userApi } from './client'

export interface AfterSaleCase {
  id: number
  order_id: number
  order_no: string
  kind: 'sms' | 'supplier' | 'unsupported'
  status: string
  requested_amount: string
  approved_amount: string
  currency: string
  uses: number
  total_uses: number
  reason: string
  admin_note: string
  upstream_status: string
  created_at: string
  updated_at: string
  cash_status: 'none' | 'frozen' | 'paid' | 'canceled'
  cash_amount: string
  cash_channel: string
  cash_recipient: string
  payout_reference: string
}
export interface AfterSaleEligibility {
  order_id: number
  order_no: string
  kind: 'sms' | 'supplier' | 'unsupported'
  eligible: boolean
  reason: string
  deadline?: string | null
  refundable_amount: string
  currency: string
  total_uses: number
  unused_uses: number
  request?: AfterSaleCase | null
}
export const afterSalesAPI = {
  eligibility: (orderNo: string) => userApi.get(`/aftersales/orders/${encodeURIComponent(orderNo)}`),
  request: (orderNo: string, reason: string, requestId: string) => userApi.post(`/aftersales/orders/${encodeURIComponent(orderNo)}/requests`, { reason, request_id: requestId }),
}
