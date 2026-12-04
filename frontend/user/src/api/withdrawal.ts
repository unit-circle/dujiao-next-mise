import { userApi } from './client'

export interface WithdrawalPolicy {
  enabled: boolean
  minimum_amount: string
  fee_fixed: string
  fee_percent: string
  currency: string
  channels: string[]
}
export interface Withdrawal {
  id: number
  status: string
  amount: string
  debit: string
  fee: string
  payout: string
  currency: string
  channel: string
  recipient: string
  receipt_id: number
  admin_note: string
  payout_reference: string
  created_at: string
}
export interface WithdrawalSummary {
  available_balance: string
  frozen_balance: string
  total_balance: string
  withdrawable_balance: string
  sources_verified: boolean
  policy: WithdrawalPolicy
}
export const withdrawalAPI = {
  list: (page = 1) => userApi.get('/wallet/withdrawals', { params: { page } }),
  apply: (data: { request_id: string; amount: string; channel: string; recipient: string; receipt_id: number }) => userApi.post('/wallet/withdrawals', data),
  sendCode: (id: number) => userApi.post(`/wallet/withdrawals/${id}/send-code`, {}),
  confirm: (id: number, code: string) => userApi.post(`/wallet/withdrawals/${id}/confirm`, { code }),
  cancel: (id: number) => userApi.post(`/wallet/withdrawals/${id}/cancel`, {}),
  upload: (file: File) => { const form = new FormData(); form.append('file', file); return userApi.post('/wallet/withdrawal-receipts', form) },
  receipt: async (id: number) => {
    const result = await userApi.get(`/wallet/withdrawal-receipts/${id}`, { blob: true })
    if (!(result.data instanceof Blob) || result.data.type !== 'image/png') {
      let message = ''
      if (result.data instanceof Blob) { try { message = JSON.parse(await result.data.text()).msg || '' } catch { /* Not an image or a valid error envelope. */ } }
      throw new Error(message)
    }
    return result
  },
  alert: () => userApi.get('/wallet/balance-alert'),
  setAlert: (enabled: boolean, threshold: string) => userApi.put('/wallet/balance-alert', { enabled, threshold }),
}
