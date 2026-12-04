export interface SmsCapacityProduct { id: number; available_uses: number; available_quantity: number; capacity_ready: boolean; capacity_reason?: string }
export function isSmsProduct(value: any): boolean {
  return [value?.spec_values, ...(Array.isArray(value?.skus) ? value.skus.map((sku: any) => sku?.spec_values) : [])].some(spec => Number.isSafeInteger(Number(spec?.sms_receive_uses)) && Number(spec.sms_receive_uses) > 0 && ['direct', 'card'].includes(spec.sms_receive_mode))
}
export function smsCapacityQuantity(value?: SmsCapacityProduct | null): number | null {
  return value?.capacity_ready === true && Number.isSafeInteger(value.available_quantity) && value.available_quantity >= 0 ? value.available_quantity : null
}
export function smsImageFallback(product: any): string { return isSmsProduct(product) ? '/images/gpt-sms.png' : '' }
