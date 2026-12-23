// The services a healing rule takes the alerts of, saved as one regular expression over a whole service
// (lib/services.ts): people tick those there are, monitors by their names, or write the expression.
import { useState } from 'react'
import { Icon } from '../../icons'
import { useI18n } from '../../lib/i18n'
import { servicesExpr, servicesOf } from '../../lib/services'
import { Field } from '../../ui'
import { Check } from './monitor-form'

// ServiceChoice is a service of GET /healing-rules: a monitor's, with its name, or one that only alerts name.
export type ServiceChoice = { service: string; name?: string }

// servicesText is an expression for people: the names of the services it lists, the first few of them, or itself.
export function servicesText(expr: string | undefined, known: ServiceChoice[], comma: string, most = Infinity): string {
  const list = servicesOf(expr)
  if (!list) return expr ?? ''
  const names = list.map(s => known.find(k => k.service === s)?.name || s)
  return names.slice(0, most).join(comma) + (names.length > most ? ' +' + (names.length - most) : '')
}

export function ServiceField({ value, services, error, onChange }: { value: string; services: ServiceChoice[]; error?: string; onChange: (v: string) => void }) {
  const { t } = useI18n()
  const [byList, setByList] = useState(() => servicesOf(value) !== undefined)
  const [first] = useState(() => servicesOf(value) ?? []) // those chosen when it opened stand first
  const [written, setWritten] = useState(value) // the expression a list cannot show, kept while the list is tried
  const [query, setQuery] = useState('')
  const chosen = servicesOf(value) ?? []
  const all = [...first.map(s => services.find(x => x.service === s) ?? { service: s }), ...services.filter(s => !first.includes(s.service))]
  const q = query.trim().toLowerCase()
  const shown = all.filter(s => !q || (s.name ?? '').toLowerCase().includes(q) || s.service.toLowerCase().includes(q))

  const list = (on: boolean) => {
    if (on === byList) return
    setByList(on)
    if (on && servicesOf(value) === undefined) {
      setWritten(value)
      onChange('')
    } else if (!on && !value && servicesOf(written) === undefined) onChange(written)
  }
  const way = (on: boolean, text: string) => <label><input type="radio" name="rule-services" checked={byList === on} onChange={() => list(on)} />{text}</label>
  return (
    <Field label={t('Services')} error={error} help={byList ? undefined : t('Such as pay-.*, for the whole name. Empty matches every service.')}>
      <div className="member-picker rule-services">
        <div className="segmented-choice" role="radiogroup" aria-label={t('Services')}>{way(true, t('From a list'))}{way(false, t('Regular expression'))}</div>
        {byList ? <>
          <div className="rule-services-head">
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" value={query} placeholder={t('Search services')} aria-label={t('Search services')} onChange={e => setQuery(e.target.value)} />
            </label>
            <span className="muted-text" role="status">{chosen.length > 0 ? t('{count} selected', { count: chosen.length }) : t('Every service')}</span>
            {chosen.length > 0 && <button type="button" className="button btn-sm" onClick={() => onChange('')}>{t('Clear')}</button>}
          </div>
          {all.length > 0 && (
            <div className="mon-checks mon-checks-scroll">
              {shown.map(s => (
                <Check key={s.service} label={s.name || s.service} hint={s.name && s.name !== s.service ? s.service : undefined} checked={chosen.includes(s.service)}
                  onChange={on => onChange(servicesExpr(on ? [...chosen, s.service] : chosen.filter(x => x !== s.service)))} />
              ))}
              {shown.length === 0 && <p className="muted-text">{t('No matches')}</p>}
            </div>
          )}
        </> : <input className="mono-input" aria-label={t('Regular expression')} spellCheck={false} value={value} onChange={e => onChange(e.target.value)} />}
      </div>
    </Field>
  )
}
