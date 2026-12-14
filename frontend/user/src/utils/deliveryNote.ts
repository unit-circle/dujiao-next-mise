import { descriptionLinks, type DescriptionPart } from './descriptionLinks.ts'

// Leave plain notes untouched. Explicit spans use [label, URL], with '' for
// unlinked addresses so automatic detection won't immediately link them again.
export type NoteSpan = string | [string, string]
const prefix = 'note:v1:'

export function noteUrl(value: string): string | undefined {
  try {
    const url = new URL(value)
    // No path, query, domain or reachability filtering. Only prevent executable URLs.
    if (url.protocol === 'http:' || url.protocol === 'https:') return url.href
  } catch {
    return
  }
}

export function readNote(value: string): NoteSpan[] {
  if (value.startsWith(prefix)) {
    try {
      const spans: unknown = JSON.parse(value.slice(prefix.length))
      if (Array.isArray(spans) && spans.length && spans.every(span =>
        typeof span === 'string' || (Array.isArray(span) && span.length === 2 &&
          typeof span[0] === 'string' && typeof span[1] === 'string')
      )) return spans
    } catch {
      // Preserve literal text that happens to start with the format marker.
    }
  }
  return [value]
}

export function writeNote(spans: NoteSpan[]): string {
  if (!spans.length) return ''
  if (spans.every(span => typeof span === 'string')) {
    const plain = spans.join('')
    if (!plain.startsWith(prefix)) return plain
  }
  return prefix + JSON.stringify(spans)
}

export function displayNote(value: string): DescriptionPart[] {
  return readNote(value).flatMap(span => {
    if (typeof span !== 'string') return [{ text: span[0], href: noteUrl(span[1]) }]
    return descriptionLinks(span).map(({ text, href }) => ({ text, href: href && noteUrl(text) }))
  })
}
