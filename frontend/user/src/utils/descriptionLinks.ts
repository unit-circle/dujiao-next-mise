export type DescriptionPart = { text: string; href?: string }

/** Split plain supplier help text without interpreting any of it as HTML. */
export function descriptionLinks(text: string): DescriptionPart[] {
  const parts: DescriptionPart[] = []
  const pattern = /https?:\/\/[^\s<>"'`，。；！？、（）【】]+/giu
  let offset = 0
  for (const match of text.matchAll(pattern)) {
    const start = match.index!
    const candidate = match[0].replace(/[.,;!?:)\]}]+$/u, '')
    if (!candidate) continue
    let url: URL
    try { url = new URL(candidate) } catch { continue }
    if (!['http:', 'https:'].includes(url.protocol) || !url.hostname || url.username || url.password || /[\u0000-\u001f\u007f\u200b-\u200f\u202a-\u202e\u2060-\u206f]/u.test(candidate)) continue
    if (start > offset) parts.push({ text: text.slice(offset, start) })
    parts.push({ text: candidate, href: url.href })
    offset = start + candidate.length
  }
  if (offset < text.length) parts.push({ text: text.slice(offset) })
  return parts.length ? parts : [{ text }]
}
