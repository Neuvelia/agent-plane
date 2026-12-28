import { en, type MessageKey } from './en'

export type { MessageKey }

/** The app is written in English only (ADR-0090); numbers, dates and plurals are formatted as English. */
export const LOCALE = 'en'

export type Params = Record<string, string | number>

// Messages are "text {param}" with one optional plural form:
//   {name, plural, one {# thing} other {# things}}
// '#' is the count. Nothing else is interpreted, and a value is never parsed.
const PLURAL = /\{(\w+), plural,((?:\s*\w+ \{[^{}]*\})+)\s*\}/g
const FORM = /(\w+) \{([^{}]*)\}/g

export function format(message: string, params: Params = {}): string {
  const withPlurals = message.replace(PLURAL, (_, name: string, forms: string) => {
    const count = Number(params[name] ?? 0)
    const table: Record<string, string> = {}
    for (const m of forms.matchAll(FORM)) table[m[1]!] = m[2]!
    const category = new Intl.PluralRules(LOCALE).select(count)
    const text = table[category] ?? table.other ?? ''
    return text.replace(/#/g, new Intl.NumberFormat(LOCALE).format(count))
  })
  return withPlurals.replace(/\{(\w+)\}/g, (whole, name: string) => (name in params ? String(params[name]) : whole))
}

/** The text of a key, with its parameters filled in. An unknown key is shown as itself. */
export function translate(key: MessageKey, params?: Params): string {
  return format(en[key] ?? key, params)
}

const I18N = Object.freeze({ t: translate })

/** The catalogue as components read it: `const { t } = useI18n()`. */
export function useI18n(): typeof I18N {
  return I18N
}

export function formatDateTime(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : new Intl.DateTimeFormat(LOCALE, { dateStyle: 'short', timeStyle: 'medium' }).format(d)
}
