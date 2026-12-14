export function checkoutCopyText(settings: unknown, locale: string, field: string, fallback: string): string {
  if (!settings || typeof settings !== 'object') return fallback
  const localized = (settings as Record<string, unknown>)[locale]
  if (!localized || typeof localized !== 'object') return fallback
  const text = (localized as Record<string, unknown>)[field]
  return typeof text === 'string' && text.trim() ? text : fallback
}
