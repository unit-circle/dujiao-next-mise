export interface DirectField {
  key: string
  type?: string
  defaultValue?: string
  showWhen?: { key: string; value: string }
}

export function directFieldDefaults(fields: DirectField[]): Record<string, string> {
  return Object.fromEntries(fields.filter(field => field.type === 'select' && field.defaultValue).map(field => [field.key, field.defaultValue!]))
}

export function visibleDirectFields<T extends DirectField>(fields: T[], inputs: Record<string, string>): T[] {
  const values = { ...directFieldDefaults(fields), ...inputs }
  const byKey = new Map(fields.map(field => [field.key, field]))
  function visible(field: T, seen = new Set<string>()): boolean {
    if (seen.has(field.key)) return false
    if (!field.showWhen) return true
    seen.add(field.key)
    const parent = byKey.get(field.showWhen.key)
    return Boolean(parent && values[parent.key] === field.showWhen.value && visible(parent, seen))
  }
  return fields.filter(field => visible(field))
}

export function directFieldSubmission(fields: DirectField[], inputs: Record<string, string>): Record<string, string> {
  const values = { ...directFieldDefaults(fields), ...inputs }
  return Object.fromEntries(visibleDirectFields(fields, values).filter(field => values[field.key] !== undefined).map(field => [field.key, values[field.key]!]))
}

export function directErrorMessage(error: unknown, fallback: string): string {
  const message = error instanceof Error ? error.message : undefined
  return typeof message === 'string' && message.length > 0 && message.length <= 240 ? message : fallback
}
