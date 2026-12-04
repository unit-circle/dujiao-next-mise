// Shared SKU labels stay independent of the Vue app so order/cart snapshots can
// be formatted without loading every storefront language bundle.
export const smsSkuLabels: Record<string, { uses: string; direct: string; card: string }> = {
  'zh-CN': { uses: '{count} 次', direct: '直接到账', card: '卡密交付' },
  'zh-TW': { uses: '{count} 次', direct: '直接到帳', card: '卡密交付' },
  'en-US': { uses: '{count} uses', direct: 'Account credit', card: 'Redemption card' },
}
