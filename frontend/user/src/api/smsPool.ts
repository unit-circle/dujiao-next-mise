import { userApi } from './client'

export interface NumberCountry { id: number; name: string; code: string }
export interface NumberQuote { id: string; country_id: number; country_name: string; country_code: string; price_cny: string; expires_at: string }
export type NumberPaymentMethod = 'balance' | 'alipay' | 'wechat'
export interface NumberOrder { payment_method?: NumberPaymentMethod; commerce_order_no?: string; payment_expires_at?: string; id: string; quote_id: string; country_name: string; country_code: string; price_cny: string; phone: string; sms_code: string; full_sms: string; status: string; cancel_requested: boolean; expires_at?: string; created_at: string }
export const smsPoolAPI = {
  countries: () => userApi.get('/sms-receive/countries'),
  quote: (country_id: number) => userApi.post('/sms-receive/quotes', { country_id }),
  buy: (quote_id: string, payment_method: NumberPaymentMethod = 'balance') => userApi.post('/sms-receive/numbers', { quote_id, payment_method }),
  orders: (page = 1) => userApi.get('/sms-receive/numbers', { params: { page, page_size: 20 } }),
  order: (id: string) => userApi.get(`/sms-receive/numbers/${encodeURIComponent(id)}`),
  refresh: (id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/refresh`, {}),
  cancel: (id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/cancel`, {}),
  wallet: () => userApi.get('/wallet'),
}
