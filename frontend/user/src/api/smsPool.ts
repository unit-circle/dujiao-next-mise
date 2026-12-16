import { userApi } from './client'

export type PricingMode = 'success' | 'cheapest'
export interface SMSService { id: number; name: string }
export interface ServiceCatalog { countries: NumberCountry[]; recommendation?: NumberCountry }
export interface NumberCountry { stock?: number; success_rate?: number; rate_measured?: boolean; id: number; name: string; code: string; price_cny?: string }
export interface NumberQuote { service_id: number; service_name: string; pricing_mode: PricingMode; stock?: number; success_rate?: number; rate_measured?: boolean; id: string; country_id: number; country_name: string; country_code: string; price_cny: string; expires_at: string }
export type NumberPaymentMethod = 'balance' | 'alipay' | 'wechat'
export interface NumberOrder { resend_of?: string; resend_id?: string; service_id?: number; service_name?: string; pricing_mode?: PricingMode; payment_method?: NumberPaymentMethod; commerce_order_no?: string; payment_expires_at?: string; id: string; quote_id: string; country_name: string; country_code: string; price_cny: string; phone: string; sms_code: string; full_sms: string; status: string; cancel_requested: boolean; expires_at?: string; created_at: string }
export const smsPoolAPI = {
  services: () => userApi.get('/sms-receive/services'),
  rate: (service_id: number, country_id: number) =>
    userApi.get('/sms-receive/country-rate', { params: { service_id, country_id }, silentBusinessError: true }),
  catalog: (service_id: number, pricing_mode: PricingMode) =>
    userApi.get('/sms-receive/catalog', { params: { service_id, pricing_mode } }),
  quote: (service_id: number, pricing_mode: PricingMode, country_id: number) =>
    userApi.post('/sms-receive/quotes', { service_id, pricing_mode, country_id }),
  buy: (quote_id: string, payment_method: NumberPaymentMethod = 'balance') => userApi.post('/sms-receive/numbers', { quote_id, payment_method }),
  orders: (page = 1, page_size = 10) => userApi.get('/sms-receive/numbers', { params: { page, page_size } }),
  order: (id: string) => userApi.get(`/sms-receive/numbers/${encodeURIComponent(id)}`),
  refresh: (id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/refresh`, {}),
  cancel: (id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/cancel`, {}),
  quoteResend: (id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/resend-quote`, {}),
  confirmResend: (id: string, quote_id: string) => userApi.post(`/sms-receive/numbers/${encodeURIComponent(id)}/resend`, { quote_id }),
  wallet: () => userApi.get('/wallet'),
}
