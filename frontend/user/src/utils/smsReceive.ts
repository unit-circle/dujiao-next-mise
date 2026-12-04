export interface SmsLeaseState {
  status?: string
  pending_action?: string
  can_change?: boolean
  can_release?: boolean
  quota_charged?: boolean | null
  sms_code?: string
}

const terminalStates = new Set(['received', 'completed', 'released', 'expired', 'failed', 'canceled', 'cancelled'])
const knownStates = new Set(['creating', 'allocating', 'waiting', 'active', 'pending', 'received', 'completed', 'released', 'expired', 'failed', 'unknown', 'canceled', 'cancelled'])

export function smsStatusKey(status?: string): string {
  const value = String(status || '').toLowerCase()
  return knownStates.has(value) ? value : 'unknown'
}

export function smsNeedsRefresh(lease: SmsLeaseState): boolean {
  return Boolean(lease.pending_action) || !terminalStates.has(String(lease.status || '').toLowerCase())
}

export function smsCanAct(lease: SmsLeaseState, action: 'change' | 'release', busy: boolean): boolean {
  return !busy && !lease.pending_action && lease[`can_${action}`] === true
}

export function smsRemainingSeconds(expiresAt: string | null | undefined, now = Date.now()): number | null {
  if (!expiresAt) return null
  const expiry = Date.parse(expiresAt)
  if (!Number.isFinite(expiry)) return null
  return Math.max(0, Math.ceil((expiry - now) / 1000))
}

export function smsChargeKey(charged: boolean | null | undefined): string {
  return charged === true ? 'chargedOnce' : charged === false ? 'notCharged' : 'chargePending'
}

export function smsOrderMode(order: any): 'direct' | 'card' | null {
  const orders = [order, ...(Array.isArray(order?.children) ? order.children : [])]
  for (const current of orders) {
    for (const item of Array.isArray(current?.items) ? current.items : []) {
      const spec = item?.sku_snapshot?.spec_values
      if (!spec || !Number.isSafeInteger(Number(spec.sms_receive_uses)) || Number(spec.sms_receive_uses) <= 0) continue
      if (spec.sms_receive_mode === 'direct' || spec.sms_receive_mode === 'card') return spec.sms_receive_mode
    }
  }
  return null
}

export function smsOrderId(value: unknown): number | null {
  if (typeof value !== 'string' || !/^[1-9]\d*$/.test(value)) return null
  const id = Number(value)
  return Number.isSafeInteger(id) ? id : null
}

// Display only: SMS packages use the existing manual inventory model, while
// their paid-order hook delivers quota/cards automatically. Never mutate it.
export function displayFulfillmentType(source: any, fallback?: string): string {
  const specs = [source?.sku_snapshot?.spec_values, source?.skuSpecValues, source?.spec_values,
    ...(Array.isArray(source?.skus) ? source.skus.map((sku: any) => sku?.spec_values) : [])]
  const automatic = specs.some(spec => Number.isSafeInteger(Number(spec?.sms_receive_uses))
    && Number(spec?.sms_receive_uses) > 0 && ['direct', 'card'].includes(spec?.sms_receive_mode))
  return automatic ? 'auto' : fallback ?? source?.fulfillment_type ?? source?.fulfillmentType ?? ''
}
