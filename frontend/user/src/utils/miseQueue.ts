// LocalStorage-backed queue of verified direct-quote tickets for batch checkout.
// Each entry survives reloads; expired entries are pruned lazily on read/write.

export interface QueuedQuote {
  ticket: string
  label: string
  amount: string
  currency: string
  expiresAt: number // epoch ms of the supplier quote expiry
  addedAt: number
}

const KEY = 'mise.quoteQueue'
export const MISE_QUEUE_MAX = 10
// Quotes must have more than this much life left to be batch-payable.
export const MISE_QUEUE_MIN_TTL_MS = 45_000

function read(): QueuedQuote[] {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    return Array.isArray(parsed) ? parsed.filter(isQueuedQuote) : []
  } catch {
    return []
  }
}

function isQueuedQuote(v: unknown): v is QueuedQuote {
  if (typeof v !== 'object' || v === null) return false
  const q = v as QueuedQuote
  return typeof q.ticket === 'string' && q.ticket.length > 0
    && typeof q.label === 'string'
    && typeof q.amount === 'string'
    && typeof q.currency === 'string'
    && typeof q.expiresAt === 'number'
    && typeof q.addedAt === 'number'
}

function write(items: QueuedQuote[]) {
  try {
    localStorage.setItem(KEY, JSON.stringify(items))
  } catch {
    // Storage full or unavailable — queue stays in-memory only for this tab.
  }
}

function alive(q: QueuedQuote, now = Date.now()): boolean {
  return q.expiresAt - now > MISE_QUEUE_MIN_TTL_MS
}

export function queueList(): QueuedQuote[] {
  const items = read().filter(q => alive(q))
  write(items)
  return items
}

export function queueAdd(item: QueuedQuote): { ok: boolean; reason?: 'full' | 'duplicate' | 'expired' } {
  const items = queueList()
  if (items.some(q => q.ticket === item.ticket)) return { ok: false, reason: 'duplicate' }
  if (!alive(item)) return { ok: false, reason: 'expired' }
  if (items.length >= MISE_QUEUE_MAX) return { ok: false, reason: 'full' }
  items.push(item)
  write(items)
  return { ok: true }
}

export function queueRemove(ticket: string) {
  write(queueList().filter(q => q.ticket !== ticket))
}

export function queueClear() {
  write([])
}

export function queueTickets(): string[] {
  return queueList().map(q => q.ticket)
}
