import { useEffect, useRef } from 'react'
import type { ReactNode } from 'react'
import type { Draft } from '../lib/draft'
import { useI18n } from '../lib/i18n'

// Labels name each field of a form, with how its value is written where it is not plain text, a list of names or a
// switch. A field that holds others has names for these.
type Label<V> = string | [label: string, text: (value: V) => string]
export type Labels<F> = { [K in keyof F]-?: Label<F[K]> | { [P in keyof NonNullable<F[K]>]?: Label<NonNullable<F[K]>[P]> } }

// Changed is what someone else changed in the object of a form that is open, and what it is now. What was typed stays:
// the form goes on from what they saved, or is closed without saving.
export function Changed<F extends object>({ draft, labels }: { draft: Draft<F>; labels: Labels<F> }) {
  const { t } = useI18n()
  const at = useRef<HTMLDivElement>(null)
  const shown = !!draft.theirs
  useEffect(() => { if (shown) at.current?.scrollIntoView({ block: 'center' }) }, [shown])
  if (!draft.theirs) return null
  const { from, to } = draft.theirs
  const plain = (v: unknown): string => {
    if (typeof v === 'boolean') return v ? t('On') : t('Off')
    if (Array.isArray(v)) return v.map(plain).join(t(', '))
    if (typeof v !== 'object' || v === null) return String(v ?? '')
    if ('name' in v) return String(v.name)
    return Object.entries(v).map(([k, x]) => k + '=' + plain(x)).join(t(', '))
  }
  type Row = [key: string, label: string, was: string, now: string]
  const row = (key: string, label: Label<never>, was: unknown, now: unknown): Row => {
    const write = (v: unknown) => (typeof label === 'string' ? plain(v) : label[1](v as never))
    return [key, typeof label === 'string' ? label : label[0], write(was), write(now)]
  }
  const rows = (Object.keys(to) as (keyof F & string)[]).flatMap((k): Row[] => {
    const label = labels[k] as Label<never> | Record<string, Label<never>>
    if (typeof label === 'string' || Array.isArray(label)) return [row(k, label, from[k], to[k])]
    const [was, now] = [(from[k] ?? {}) as Record<string, unknown>, (to[k] ?? {}) as Record<string, unknown>]
    return Object.keys(label).filter(p => JSON.stringify(was[p]) !== JSON.stringify(now[p])).map(p => row(k + '.' + p, label[p], was[p], now[p]))
  })
  return (
    <div ref={at} className="callout callout-warning form-changed" role="alert">
      <p>{t('Someone changed this meanwhile.')}</p>
      {rows.length > 0 && <dl>{rows.map(([key, label, was, now]) => <div key={key}><dt>{label}</dt><dd>{was && <><s>{was}</s> </>}{now || '–'}</dd></div>)}</dl>}
      <button type="button" className="button btn-sm" onClick={draft.keep}>{t('Keep my changes')}</button>
    </div>
  )
}

// FormProblem is why a form was not saved: what someone else changed meanwhile, or else the error.
export function FormProblem<F extends object>({ draft, labels, error }: { draft: Draft<F>; labels: Labels<F>; error?: ReactNode }) {
  const at = useRef<HTMLParagraphElement>(null)
  useEffect(() => { if (error) at.current?.scrollIntoView({ block: 'nearest' }) }, [error])
  if (draft.theirs) return <Changed draft={draft} labels={labels} />
  return error ? <p ref={at} className="operation-error" role="alert">{error}</p> : null
}
