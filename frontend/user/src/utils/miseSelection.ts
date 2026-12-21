export type MiseDeliveryMode = 'code' | 'direct'
export type MiseUpgradeTier = 'plus' | '100' | '200' | '500'

export const MISE_UPGRADE_TIERS: MiseUpgradeTier[] = ['plus', '100', '200', '500']
export const MISE_CODEX_CUSTOM_SKU = 'codex-credits-custom-direct'
export const MISE_CODEX_ANCHOR_SKU = 'codex-credits-250-code'

export const isMiseCodexProduct = (product: { skus?: { sku_code?: string; is_active?: boolean }[] } | null | undefined): boolean =>
  Boolean(product?.skus?.some(sku => sku.sku_code === MISE_CODEX_ANCHOR_SKU && sku.is_active !== false))

export function miseCodexQuantity(value: unknown): number | null {
  if ((typeof value !== 'number' && typeof value !== 'string') || !/^\d+$/.test(String(value))) return null
  const quantity = Number(value)
  return Number.isSafeInteger(quantity) && quantity >= 250 && quantity <= 250000 && quantity % 250 === 0 ? quantity : null
}

export function miseCodexFixedSku(value: unknown): string | null {
  const quantity = miseCodexQuantity(value)
  return quantity !== null && [250, 500, 1000, 2000, 2500].includes(quantity) ? `codex-credits-${quantity}-code` : null
}

export const querySku = (value: unknown): string =>
  typeof value === 'string' ? value : Array.isArray(value) && typeof value[0] === 'string' ? value[0] : ''

export const isMiseUpgrade = (product: { slug?: string } | null | undefined): boolean =>
  product?.slug === 'chatgpt-plan-upgrade'

const MISE_CATALOG_SKUS = new Set([
  'chatgpt-go-eg-code', 'chatgpt-go-us-code',
  'chatgpt-plus-50-off-ph-code', 'chatgpt-plus-50-off-jp-code', 'chatgpt-plus-50-off-us-code',
  'chatgpt-plus-ph-code', 'chatgpt-plus-eg-code', 'chatgpt-plus-us-code',
  'chatgpt-pro-100-cl-code', 'chatgpt-pro-100-eg-code', 'chatgpt-pro-100-ph-code', 'chatgpt-pro-100-us-code',
  'chatgpt-pro-200-ph-code', 'chatgpt-pro-200-us-code', 'chatgpt-pro-500-cl-code', 'chatgpt-pro-500-us-code',
  'codex-credits-250-code', 'codex-credits-500-code', 'codex-credits-1000-code', 'codex-credits-2000-code', 'codex-credits-2500-code',
])

export const isMerchantRechargeSku = (sku: string): boolean => /^merchant-[a-z0-9][a-z0-9-]{0,80}-(?:code|direct)$/.test(sku)

export const isMiseCatalogSku = (sku: string): boolean => isMerchantRechargeSku(sku) || MISE_CATALOG_SKUS.has(sku.replace(/-direct$/, '-code'))

export const isMiseProduct = (product: { slug?: string; skus?: { sku_code?: string }[] } | null | undefined): boolean =>
  isMiseUpgrade(product) || Boolean(product?.skus?.some(sku => isMiseCatalogSku(sku.sku_code || '')))

export const miseCodeSku = (sku: string): string => sku.replace(/-direct$/, '-code')

export const miseDeliverySku = (sku: string, mode: MiseDeliveryMode): string =>
  sku.replace(/-(?:code|direct)$/, `-${mode}`)

export const miseUpgradeSku = (tier: MiseUpgradeTier): string =>
  tier === 'plus' ? 'chatgpt-upgrade-plus-direct' : `chatgpt-upgrade-pro-${tier}-direct`

export const miseUpgradeTier = (sku: string): MiseUpgradeTier | null =>
  MISE_UPGRADE_TIERS.find(tier => miseUpgradeSku(tier) === sku) || null

export const miseDeliveryMode = (sku: string): MiseDeliveryMode => isMerchantRechargeSku(sku) || sku.endsWith('-direct') ? 'direct' : 'code'
