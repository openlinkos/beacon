// The console's words. Text is written in English where it is shown, t('Add group'), and looked up in
// the catalogue Beacon serves for the person's language (GET /api/v1/i18n), the same Go catalogue the
// server's own text uses: internal/i18n/zh_*.go, keyed by the English. Rules, which TestCatalogue
// (internal/i18n/catalogue_test.go) checks:
//
//   - Pass the English as a literal: t('Delete group'), t("…") or t(`…`) without ${}. Text kept in data
//     (navigation labels, column headers declared ahead) is marked with msg('…') and shown with t(text).
//   - Placeholders are {name}: t('Delete {name}?', { name: group.name }). The Chinese entry has the same
//     placeholders, in whatever order its sentence needs.
//   - Every literal needs an entry in your area's part of the catalogue (zh_monitoring.go, zh_access.go,
//     zh_vault.go, zh_platform.go); an entry no code uses fails the test too.
//   - Dates, times, durations and numbers go through the formatters here, never through t().
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { speak } from './refusals'
import { sayTimes } from './zone'

export type Language = 'en' | 'zh'
type Vars = Record<string, string | number>

// msg marks English text kept in data for the catalogue; show it with t(text).
export function msg(text: string): string {
  return text
}

function interpolate(text: string, vars?: Vars): string {
  if (!vars) return text
  return text.replace(/\{([A-Za-z0-9_]+)\}/g, (whole, name: string) => (name in vars ? String(vars[name]) : whole))
}

type DateLike = Date | string | number | null | undefined

function toDate(d: DateLike): Date | null {
  if (d === null || d === undefined || d === '') return null
  const date = d instanceof Date ? d : new Date(d)
  return Number.isNaN(date.getTime()) || date.getTime() <= 0 ? null : date
}

type Formatters = {
  date: (d: DateLike) => string // 30 Nov 2026
  day: (d: DateLike) => string // where there is little room: 30 Nov, and with its year from a year away on
  time: (d: DateLike) => string // 14:05
  dateTime: (d: DateLike) => string // 30 Nov 2026, 14:05
  moment: (d: DateLike) => string // to the second, with the date unless it is today: 14:05:09, 30 Nov, 14:05:09
  relative: (d: DateLike, now?: number) => string // 5 minutes ago, in 2 hours, just now
  duration: (ms: number) => string // 2h 5m
  number: (n: number, options?: Intl.NumberFormatOptions) => string
  percent: (fraction: number, digits?: number) => string // 0.9995 -> 99.95%
}

// calendarDays counts the midnights from one moment to another.
const calendarDays = (from: Date, to: Date) =>
  Math.round((new Date(to).setHours(0, 0, 0, 0) - new Date(from).setHours(0, 0, 0, 0)) / 86400_000)

// formatters are the language's; entries, its catalogue, give the words Intl has none for: "just now",
// rather than Intl's "now", which reads oddly in a sentence ("set now by ada").
function formatters(language: Language, entries: Record<string, string> = {}): Formatters {
  const justNow = entries[msg('just now')] ?? 'just now'
  const locale = language === 'zh' ? 'zh-CN' : 'en-GB'
  const date = new Intl.DateTimeFormat(locale, { dateStyle: 'medium' })
  const day = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric' })
  const time = new Intl.DateTimeFormat(locale, { timeStyle: 'short' })
  const dateTime = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' })
  const clock: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }
  const second = new Intl.DateTimeFormat(locale, clock)
  const daySecond = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', ...clock })
  const yearSecond = new Intl.DateTimeFormat(locale, { year: 'numeric', month: 'short', day: 'numeric', ...clock })
  const relative = new Intl.RelativeTimeFormat(locale)
  const named = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' })
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 365 * 86400], ['month', 30 * 86400], ['week', 7 * 86400], ['day', 86400], ['hour', 3600], ['minute', 60], ['second', 1],
  ]
  const unitFormat = (unit: string) => new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'narrow' })
  const durationUnits: [Intl.NumberFormat, number][] = [
    [unitFormat('day'), 86400], [unitFormat('hour'), 3600], [unitFormat('minute'), 60], [unitFormat('second'), 1],
  ]
  return {
    date: d => { const x = toDate(d); return x ? date.format(x) : '' },
    day: d => { const x = toDate(d); return x ? (Math.abs(x.getTime() - Date.now()) < 365 * 86400_000 ? day : date).format(x) : '' },
    time: d => { const x = toDate(d); return x ? time.format(x) : '' },
    dateTime: d => { const x = toDate(d); return x ? dateTime.format(x) : '' },
    moment: d => {
      const x = toDate(d)
      if (!x) return ''
      const now = new Date()
      return (calendarDays(x, now) === 0 ? second : x.getFullYear() === now.getFullYear() ? daySecond : yearSecond).format(x)
    },
    relative: (d, now = Date.now()) => {
      const x = toDate(d)
      if (!x) return ''
      const seconds = (x.getTime() - now) / 1000
      if (Math.round(seconds) === 0) return justNow
      for (const [unit, size] of units) {
        if (Math.abs(seconds) < size && unit !== 'second') continue
        // Days have names ("tomorrow"), which go by the calendar rather than by 24 hours.
        return unit === 'day' ? named.format(calendarDays(new Date(now), x), unit) : relative.format(Math.round(seconds / size), unit)
      }
      return ''
    },
    duration: ms => {
      let seconds = Math.max(0, Math.round(ms / 1000))
      if (seconds === 0) return durationUnits[3][0].format(0)
      const parts: string[] = []
      for (const [format, size] of durationUnits) {
        if (seconds >= size && parts.length < 2) {
          parts.push(format.format(Math.floor(seconds / size)))
          seconds %= size
        } else if (parts.length) break
      }
      return parts.join(language === 'zh' ? '' : ' ')
    },
    number: (n, options) => new Intl.NumberFormat(locale, options).format(n),
    percent: (fraction, digits = 2) => new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: digits }).format(fraction),
  }
}

type LanguageName = { code: Language; name: string } // the name in that language

export type I18n = {
  language: Language
  languages: LanguageName[] // the languages Beacon speaks, for a menu of them
  t: (text: string, vars?: Vars) => string
  format: Formatters
  setLanguage: (language: Language) => Promise<void>
}

const english: I18n = {
  language: 'en',
  languages: [],
  t: interpolate,
  format: formatters('en'),
  setLanguage: async () => undefined,
}

const I18nContext = createContext<I18n>(english)

export function useI18n(): I18n {
  return useContext(I18nContext)
}

// useT is the t() of the person's language.
export function useT(): I18n['t'] {
  return useContext(I18nContext).t
}

type Catalogue = { language: Language; entries: Record<string, string>; languages: LanguageName[] }

// loadCatalogue reads the catalogue for language, or for the browser's when there is none.
async function loadCatalogue(language?: Language): Promise<Catalogue> {
  const response = await fetch('/api/v1/i18n' + (language ? '?lang=' + language : ''), {
    credentials: 'same-origin', headers: { Accept: 'application/json' },
  })
  if (!response.ok) throw new Error(response.statusText)
  const body: { language?: string; entries?: Record<string, string>; languages?: LanguageName[] } = await response.json()
  return { language: body.language === 'zh' ? 'zh' : 'en', entries: body.entries ?? {}, languages: body.languages ?? [] }
}

// I18nProvider shows children in language once its catalogue is here; on a change of language the
// page stays in the old one until the new catalogue has come. Without a language it takes the one
// Beacon gives the browser (a public page). onChange keeps a new choice (PUT /api/v1/me/preferences)
// and resolves when it is kept. zone is the one of Beacon's settings, for the hover of every <time>.
export function I18nProvider({ language, zone, onChange, fallback = null, children }: {
  language?: Language
  zone?: string
  onChange?: (language: Language) => Promise<void>
  fallback?: ReactNode
  children: ReactNode
}) {
  const [catalogue, setCatalogue] = useState<Catalogue | null>(null)
  useEffect(() => {
    let live = true
    loadCatalogue(language).then(
      c => {
        if (!live) return
        speak({ language: c.language, t: (text, vars) => interpolate(c.entries[text] ?? text, vars) })
        setCatalogue(c)
      },
      () => { if (live) setCatalogue(prev => ({ language: language ?? 'en', entries: {}, languages: prev?.languages ?? [] })) }, // English rather than nothing
    )
    return () => { live = false }
  }, [language])

  const setLanguage = useCallback(async (next: Language) => {
    await onChange?.(next)
  }, [onChange])

  const value = useMemo<I18n | null>(() => {
    if (!catalogue) return null
    const { entries, languages } = catalogue
    return {
      language: catalogue.language,
      languages,
      t: (text, vars) => interpolate(entries[text] ?? text, vars),
      format: formatters(catalogue.language, entries),
      setLanguage,
    }
  }, [catalogue, setLanguage])

  useEffect(() => {
    if (catalogue) document.documentElement.lang = catalogue.language === 'zh' ? 'zh-CN' : 'en'
  }, [catalogue])
  useEffect(() => value ? sayTimes(document, value.format.dateTime, value.language === 'zh' ? 'zh-CN' : 'en-GB', zone) : undefined, [value, zone])

  if (!value) return <>{fallback}</>
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}
