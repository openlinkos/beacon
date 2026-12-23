// Activity is what was done through the bastion over the range: a number for each kind of record, with what it
// was the time before, and the chosen one's course, people's part and agents' apart. It opens on the kind whose course
// says most (course.ts), which stays until another is chosen or the range changes. A press on a bar opens what it counts.
import { useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, PointerEvent } from 'react'
import { useI18n } from '../../lib/i18n'
import { href, Link, navigate } from '../../lib/router'
import { Roll } from '../../ui'
import { busiest } from './course'

// Figure is a number over the range, the time before it, and its course; agents is their part of the course.
export type Figure = { value: number | null; previous: number | null; seconds?: number; failed?: number; series: (number | null)[]; agents?: (number | null)[] }
export type Query = Record<string, string>
// Kind is one kind of record: to is its list over a time, more what the way to it says.
export type Kind = { key: string; label: string; figure: Figure; to: (time: Query) => string; more: string }

const hour = 3_600_000
const day = 24 * hour

// ticks are the round moments of the range in the reader's own time: every three hours of a day, else midnights.
function ticks(from: number, to: number): number[] {
  const step = to - from <= day ? 3 : to - from <= 7 * day ? 24 : 120
  const at = new Date(from)
  at.setMinutes(0, 0, 0)
  if (step === 3) at.setHours(Math.ceil((at.getHours() + 1) / 3) * 3)
  else at.setHours(24)
  const out: number[] = []
  while (at.getTime() < to) {
    out.push(at.getTime())
    if (step === 3) at.setHours(at.getHours() + 3)
    else at.setDate(at.getDate() + step / 24)
  }
  return out
}

// top is the axis' highest value, a round number with a whole half.
function top(most: number): number {
  if (most <= 2) return 2
  const unit = 10 ** Math.floor(Math.log10(most))
  return [1, 2, 4, 6, 10].map(n => n * unit).find(n => n >= most && n % 2 === 0) ?? 10 * unit
}

export function Activity({ kinds, time, from, to, bucket }: { kinds: Kind[]; time: Query; from: number; to: number; bucket: number }) {
  const { t, format } = useI18n()
  const [asked, choose] = useState<string>()
  const first = useMemo(() => busiest(kinds).key, [bucket])
  const chosen = kinds.find(k => k.key === (asked ?? first)) ?? kinds[0]
  const tabs = useRef<HTMLDivElement>(null)
  const walk = (e: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key]
    if (!step) return
    e.preventDefault()
    const next = (kinds.indexOf(chosen) + step + kinds.length) % kinds.length
    choose(kinds[next].key)
    tabs.current?.querySelectorAll<HTMLElement>('[role=tab]')[next]?.focus()
  }
  return (
    <section className="ov-activity" aria-label={t('Bastion')}>
      <div className="ov-kinds" role="tablist" aria-label={t('Bastion')} ref={tabs} onKeyDown={walk}>
        {kinds.map(k => {
          const { value, previous, failed } = k.figure
          const change = value === null || previous === null ? 0 : Math.round(value - previous)
          return (
            <button key={k.key} type="button" role="tab" id={'ov-tab-' + k.key} aria-controls="ov-course" aria-selected={k === chosen} tabIndex={k === chosen ? 0 : -1} onClick={() => choose(k.key)}>
              <span className="ov-label">{k.label}</span>
              <span className="ov-value">
                {value === null ? '–' : <Roll text={format.number(value)} />}
                {!!failed && <small data-tone="danger">{t('{count} failed', { count: failed })}</small>}
                {!failed && !!change && <small title={t('Before: {value}', { value: format.number(previous!) })}>{change > 0 ? '↑' : '↓'} {format.number(Math.abs(change))}</small>}
              </span>
            </button>
          )
        })}
      </div>
      <div className="ov-course" role="tabpanel" id="ov-course" aria-labelledby={'ov-tab-' + chosen.key}>
        <p className="ov-key">
          <span data-who="person">{t('People')}</span>
          <span data-who="agent">{t('Agents')}</span>
          <Link href={href(chosen.to(time))}>{chosen.more}</Link>
        </p>
        <Bars key={chosen.key} kind={chosen} from={from} to={to} bucket={bucket} />
      </div>
    </section>
  )
}

// Bars is a kind's course: a bar for each stretch of time, agents' part on top of people's.
function Bars({ kind, from, to, bucket }: { kind: Kind; from: number; to: number; bucket: number }) {
  const { t, format, language } = useI18n()
  const plot = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<number | null>(null)
  const { series, agents } = kind.figure
  const most = top(Math.max(0, ...series.map(n => n ?? 0)))
  const span = to - from
  const label = (ms: number) => (span <= day ? format.time(ms) : new Intl.DateTimeFormat(language === 'zh' ? 'zh-CN' : 'en-GB', { month: 'numeric', day: 'numeric' }).format(ms))
  const when = (i: number) => {
    const a = from + i * bucket
    return span <= day ? `${format.time(a)} – ${format.time(Math.min(to, a + bucket))}` : `${label(a)} ${format.time(a)} – ${format.time(Math.min(to, a + bucket))}`
  }
  const of = (i: number) => ({ agent: agents?.[i] ?? 0, person: (series[i] ?? 0) - (agents?.[i] ?? 0) })
  const move = (e: PointerEvent) => {
    const box = plot.current!.getBoundingClientRect()
    const i = Math.floor(((e.clientX - box.left) / box.width) * series.length)
    setAt(i >= 0 && i < series.length ? i : null)
  }
  const open = () => {
    if (at === null || !series[at]) return
    const begin = from + at * bucket
    navigate(href(kind.to({ from: new Date(begin).toISOString(), to: new Date(Math.min(to, begin + bucket)).toISOString() })))
  }
  return (
    <div className="ov-chart">
      <div className="ov-plot" ref={plot} data-opens={at !== null && !!series[at] || undefined} onPointerMove={move} onPointerLeave={() => setAt(null)} onClick={open}>
        {[1, 0.5].map(y => <b key={y} className="ov-grid" style={{ bottom: `${y * 100}%` }} aria-hidden="true">{format.number(most * y)}</b>)}
        {series.map((n, i) => {
          const { person, agent } = of(i)
          return (
            <span key={i} data-at={at === i || undefined} style={{ '--i': i } as React.CSSProperties}>
              {!!n && agent > 0 && <i data-who="agent" style={{ height: `${(agent / most) * 100}%` }} />}
              {!!n && person > 0 && <i data-who="person" style={{ height: `${(person / most) * 100}%` }} />}
            </span>
          )
        })}
        {at !== null && (
          <div className="ov-tip" data-left={at > series.length * 0.7 || undefined} style={{ left: `${((at + 0.5) / series.length) * 100}%` }} aria-hidden="true">
            <time>{when(at)}</time>
            <p data-who="person">{t('People')}<b>{format.number(of(at).person)}</b></p>
            <p data-who="agent">{t('Agents')}<b>{format.number(of(at).agent)}</b></p>
          </div>
        )}
      </div>
      <div className="ov-axis" aria-hidden="true">{ticks(from, to).map(x => <span key={x} style={{ left: `${((x - from) / span) * 100}%` }}>{label(x)}</span>)}</div>
      <table className="sr-only">
        <caption>{kind.label}</caption>
        <thead><tr><th>{t('Time')}</th><th>{t('People')}</th><th>{t('Agents')}</th></tr></thead>
        <tbody>{series.map((n, i) => (n ? <tr key={i}><td>{when(i)}</td><td>{of(i).person}</td><td>{of(i).agent}</td></tr> : null))}</tbody>
      </table>
    </div>
  )
}
