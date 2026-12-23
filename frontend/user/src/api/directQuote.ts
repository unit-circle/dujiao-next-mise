import { api, userApi } from './client'

export interface QuoteField {
  key: string
  label: string
  description?: string
  type?: 'text' | 'select' | 'integer_step' | 'credential'
  control?: 'text' | 'textarea' | 'segmented'
  defaultValue?: string
  showWhen?: { key: string; value: string }
  optionLabels?: string[]
  options?: string[]
  min?: number
  max?: number
  step?: number
  maxLength?: number
  optional?: boolean
}

export const directQuoteAPI = {

  delivery: (orderNo: string) => userApi.get(`/direct-orders/${encodeURIComponent(orderNo)}`, { silentBusinessError: true }),
  updateInput: (orderNo: string, fieldKey: string, value: string, consent: boolean) => userApi.post(`/direct-orders/${encodeURIComponent(orderNo)}/input`, { fieldKey, value, consent }, { silentBusinessError: true }),
  options: (skuCode: string, upgradeTier = '') => api.get('/public/direct-options', {
    params: { sku_code: skuCode || undefined, upgrade_tier: upgradeTier || undefined },
    silentBusinessError: true,
  }),
  create: (input: { coupon_code?: string; account_team_id?: number; sku_code?: string; upgrade_tier?: string; inputs: Record<string, string>; consent: boolean }) =>
    userApi.post('/direct-quotes', input, { silentBusinessError: true }),
  status: (ticket: string) => userApi.get(`/direct-quotes/${encodeURIComponent(ticket)}`, { silentBusinessError: true }),
  order: (ticket: string) => userApi.post(`/direct-quotes/${encodeURIComponent(ticket)}/order`, {}, { silentBusinessError: true }),
  orderBatch: (tickets: string[]) => userApi.post('/direct-quotes/batch-order', { tickets }, { silentBusinessError: true }),
}
