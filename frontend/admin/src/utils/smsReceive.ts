export function validSmsProduct(input: { title: string; price_amount: string; uses: number; category_id: number; mode: string }): boolean {
  return Boolean(input.title.trim()) && /^\d+(\.\d{1,2})?$/.test(input.price_amount)
    && Number(input.price_amount) > 0 && Number(input.price_amount) <= 1000000
    && Number.isSafeInteger(input.uses) && input.uses >= 1 && input.uses <= 1000000
    && Number.isSafeInteger(input.category_id) && input.category_id > 0
    && ['direct', 'card'].includes(input.mode)
}

export function smsSettingsPayload(form: { enabled: boolean; cost_per_use: string; api_key: string }) {
  return { enabled: form.enabled, cost_per_use: form.cost_per_use, ...(form.api_key.trim() ? { api_key: form.api_key.trim() } : {}) }
}

export function smsChargeLabel(charged: unknown): string {
  return charged === true ? 'charged' : charged === false ? 'notCharged' : 'chargePending'
}

export function canVoidSmsCard(card: { can_void?: boolean; order_id?: number; available_uses?: number; reserved_uses?: number; frozen_uses?: number; status: string }): boolean {
  return card.can_void === true && !card.order_id && card.status !== 'disabled'
    && Number.isSafeInteger(card.available_uses) && Number(card.available_uses) > 0
    && card.reserved_uses === 0 && card.frozen_uses === 0
}

export function smsCardVoidReason(card: { order_id?: number; void_reason?: string }): string {
  if (card.order_id) return 'order_requires_aftersales'
  const known = ['disabled', 'sms_pending', 'refund_pending', 'no_unused_uses', 'inconsistent']
  return known.includes(card.void_reason || '') ? card.void_reason! : 'inconsistent'
}
