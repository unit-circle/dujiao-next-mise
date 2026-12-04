type SKU = { id?: number; sku_code?: string; spec_values?: unknown }
type Product = { fulfillment_type?: string; skus?: SKU[] }

export function hasSmsMetadata(value: unknown): boolean {
  return Boolean(value && typeof value === 'object'
    && ('sms_receive_uses' in value || 'sms_receive_mode' in value))
}

export function isSmsProduct(product?: Product | null): boolean {
  return Boolean(product?.skus?.some(sku => hasSmsMetadata(sku.spec_values)))
}

// Ordinary specification labels remain strings. SMS entitlement counts are
// numbers consumed by checkout, capacity reservation and paid-order delivery.
export function normalizeProductSpecValues(value: unknown): Record<string, string | number> {
  const result: Record<string, string | number> = {}
  if (!value || typeof value !== 'object') return result
  for (const [key, raw] of Object.entries(value)) {
    const text = String(raw ?? '').trim()
    if (key === 'sms_receive_uses') {
      const count = Number(text)
      result[key] = /^\d+$/.test(text) && Number.isSafeInteger(count) && count >= 1 && count <= 1000000 ? count : text
    } else if (text || key === 'sms_receive_mode') {
      result[key] = text
    }
  }
  return result
}

// An ordinary product edit may change price, imagery and stock, but must keep
// the registered SMS SKU identity and entitlement. The dedicated editor owns
// changes that also update the corresponding server-side offer.
export function smsMetadataUnchanged(original: Product | null, next: Product): boolean {
  if (!isSmsProduct(original)) return true
  if (next.fulfillment_type !== original?.fulfillment_type || next.skus?.length !== original?.skus?.length) return false
  return original!.skus!.every(sku => {
    const updated = next.skus?.find(item => item.id === sku.id)
    if (!updated || updated.sku_code !== sku.sku_code) return false
    const before = normalizeProductSpecValues(sku.spec_values)
    const after = normalizeProductSpecValues(updated.spec_values)
    return before.sms_receive_uses === after.sms_receive_uses && before.sms_receive_mode === after.sms_receive_mode
  })
}
