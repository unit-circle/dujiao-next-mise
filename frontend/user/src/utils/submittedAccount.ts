/** Read a display-only email without retaining or returning session credentials.
 * This value describes submitted account details, not a supplier identity claim.
 */
export function submittedAccountEmail(session: unknown): string {
  if (typeof session !== 'string' || session.length > 131072) return ''
  let parsed: unknown
  try { parsed = JSON.parse(session) } catch { return '' }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return ''
  const user = (parsed as Record<string, unknown>).user
  if (!user || typeof user !== 'object' || Array.isArray(user)) return ''
  const value = (user as Record<string, unknown>).email
  if (typeof value !== 'string' || value.length > 254) return ''
  // Reject invisible separators, bidi controls and line breaks before trimming.
  if (/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u.test(value)) return ''
  const email = value.trim()
  const parts = email.split('@')
  if (parts.length !== 2) return ''
  const [local = '', domain = ''] = parts
  if (!local || local.length > 64 || local.startsWith('.') || local.endsWith('.') || local.includes('..')) return ''
  if (!/^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+$/.test(local)) return ''
  const labels = domain.split('.')
  if (labels.length < 2 || !labels.every(label => /^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(label))) return ''
  return email
}
