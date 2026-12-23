// What a notification channel takes: alerts of some severities, in some hours of the week. Neither is needed.
import { Icon } from '../../icons'
import { useI18n } from '../../lib/i18n'
import { Field } from '../../ui'
import { weekdayWords } from './maintenance'
import { Check } from './monitor-form'
import { severities, severityWords } from './shared'

export type ChannelHours = { weekdays?: number[]; start_time: string; end_time: string }
export type Limits = { severities: string[]; hours: ChannelHours[] }

type T = (text: string, vars?: Record<string, string | number>) => string

const week = [1, 2, 3, 4, 5, 6, 0]
const everyDay = (h: ChannelHours) => !h.weekdays?.length || h.weekdays.length === 7

// limitsOf are a channel's limits as the form has them, every severity and every day by name.
export function limitsOf(c?: { severities?: string[]; hours?: ChannelHours[] }): Limits {
  return {
    severities: c?.severities?.length ? c.severities : [...severities],
    hours: (c?.hours ?? []).map(h => ({ ...h, weekdays: everyDay(h) ? week : h.weekdays })),
  }
}

// limitsBody is what the form says, as the server takes it: all of them is no limit.
export function limitsBody(l: Limits) {
  return {
    severities: l.severities.length === severities.length ? undefined : l.severities,
    hours: l.hours.length ? l.hours.map(h => ({ ...h, weekdays: everyDay(h) ? undefined : h.weekdays })) : undefined,
  }
}

// limitsProblem is what is missing in the form.
export function limitsProblem(t: T, l: Limits): string {
  if (!l.severities.length) return t('Choose at least one severity.')
  if (l.hours.some(h => !h.weekdays?.length)) return t('Choose at least one day.')
  return l.hours.some(h => !h.start_time || !h.end_time) ? t('Give the hours a start and an end.') : ''
}

// limitsText is a channel's limits in a line of a list: Critical · Mon, Tue 09:00–18:00.
export function limitsText(t: T, c: { severities?: string[]; hours?: ChannelHours[] }): string {
  const hours = (c.hours ?? []).map(h => {
    const days = everyDay(h) ? t('Every day') : week.filter(d => h.weekdays!.includes(d)).join() === '1,2,3,4,5' ? t('Mon to Fri')
      : week.filter(d => h.weekdays!.includes(d)).map(d => t(weekdayWords[d])).join(t(', '))
    return days + ' ' + h.start_time + '–' + h.end_time
  })
  return [c.severities?.map(s => t(severityWords[s])).join(t(', ')), ...hours].filter(Boolean).join(' · ')
}

export function LimitsFields({ value, zone, onChange }: { value: Limits; zone: string; onChange: (v: Limits) => void }) {
  const { t } = useI18n()
  const set = (i: number, h: Partial<ChannelHours>) => onChange({ ...value, hours: value.hours.map((x, k) => (k === i ? { ...x, ...h } : x)) })
  const pick = <V,>(all: readonly V[], chosen: readonly V[], x: V, on: boolean) => all.filter(y => (y === x ? on : chosen.includes(y)))
  return (
    <>
      <Field label={t('Severities')}>
        <div className="mon-weekdays">
          {severities.map(s => (
            <Check key={s} label={t(severityWords[s])} checked={value.severities.includes(s)}
              onChange={on => onChange({ ...value, severities: pick<string>(severities, value.severities, s, on) })} />
          ))}
        </div>
      </Field>
      <Field label={t('Hours')} help={value.hours.length ? t('In the time zone {zone}.', { zone }) : t('Any hour when none are given.')}>
        <div className="channel-hours">
          {value.hours.map((h, i) => (
            <div key={i} className="channel-hours-row">
              <div className="mon-weekdays">
                {week.map(d => <Check key={d} label={t(weekdayWords[d])} checked={h.weekdays!.includes(d)} onChange={on => set(i, { weekdays: pick(week, h.weekdays!, d, on) })} />)}
              </div>
              <div className="channel-hours-times">
                <input type="time" required aria-label={t('Starts')} value={h.start_time} onChange={e => set(i, { start_time: e.target.value })} />
                <span aria-hidden="true">–</span>
                <input type="time" required aria-label={t('Ends')} value={h.end_time} onChange={e => set(i, { end_time: e.target.value })} />
                <small className="muted-text">{h.end_time && h.end_time <= h.start_time && t('next day')}</small>
                <button type="button" className="button btn-sm icon-only" aria-label={t('Remove hours')} onClick={() => onChange({ ...value, hours: value.hours.filter((_, k) => k !== i) })}><Icon name="x" size="xs" /></button>
              </div>
            </div>
          ))}
          <button type="button" className="button btn-sm" disabled={value.hours.length >= 20}
            onClick={() => onChange({ ...value, hours: [...value.hours, { weekdays: [1, 2, 3, 4, 5], start_time: '09:00', end_time: '18:00' }] })}>
            <Icon name="plus" size="xs" /><span>{t('Add hours')}</span>
          </button>
        </div>
      </Field>
    </>
  )
}
