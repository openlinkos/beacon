// Overview is the first page: what needs handling, who is on which machine now, and what was done over the last
// day, week or month, by whom and where. Monitoring has its numbers at the end, and is above them only by what is
// down. It shows and links; what is done about something is done on its own page. REST: /overview, and /monitors,
// /alerts and /vault/reports for what is down now and the passwords.
import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { Icon } from '../../icons'
import { errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link, setQuery, useQueryParam } from '../../lib/router'
import { useCalled, useCan, useMe } from '../../lib/session'
import { EmptyState, PageHeader, SkeletonRows, Who } from '../../ui'
import { checkName } from '../access/machines'
import { isOwnAlert } from '../monitoring/alerts'
import type { Alert } from '../monitoring/alerts'
import { reasonText } from '../monitoring/shared'
import type { MonitorList } from '../monitoring/shared'
import { Activity } from './activity'
import type { Figure, Kind, Query } from './activity'
import { FirstSteps } from './first-steps'

// readinessWords are the reasons Beacon gives when alerts may not reach people (bridge.Ready), so that
// they are shown in the person's language.
const readinessWords = [
  msg('no Watchdog from the rule engine since start'),
  msg('the Watchdog from the rule engine stopped'),
  msg('the Feishu long connection is down'),
  msg('a Feishu API call failed in the last 10 minutes'),
  msg('the Feishu API budget for this month is used up'),
  msg('a notification channel has a failed delivery waiting to retry'),
  msg('the older webhook and Slack settings are not channels yet'),
  msg('the database takes no writes, its disk may be full'),
]

const ranges = [[1, msg('24 hours')], [7, msg('7 days')], [30, msg('30 days')]] as const
// inRange is the overview's range as a list of records has it, so that a number leads to what it counts.
const inRange: Record<number, Query> = { 1: { range: '24h' }, 7: {}, 30: { range: '30d' } }
const listOf = (path: string, own: Query = {}) => (time: Query) => { const q = new URLSearchParams({ ...own, ...time }).toString(); return path + (q && '?' + q) }
const listed = 8 // how many rows a list has before the rest is asked for

type Figures = { uptime?: Figure; outages?: Figure; sessions?: Figure; commands?: Figure; transfers?: Figure; jobs?: Figure; sign_in_failures?: Figure }
type Attention = { kind: string; id: string; name: string; at?: string; days?: number; status?: string }
type Use = { sessions?: number; commands?: number }
type Overview = {
  from: string; to: string; bucket_seconds: number
  figures: Figures
  monitors_total?: number; attention?: Attention[]
  machines?: { total: number; top: (Use & { name: string })[] }
  people?: { top: (Use & { name: string; display_name?: string; kind: string })[] }
  online?: { id: string; machine: string; actor: string; kind: string; started: string }[]
}
type VaultReport = { weak: unknown[]; reused: { count: number }[]; exposed?: unknown[] }

const minute = 60_000
// rounded is a duration without its seconds, once it has minutes.
const rounded = (ms: number) => (ms >= minute ? Math.round(ms / minute) * minute : ms)

export function OverviewPage() {
  const { t } = useI18n()
  const me = useMe()
  const monitoring = useCan('status:read|config:write')
  const alerted = useCan('status:read')
  const asked = Number(useQueryParam('days'))
  const days = asked === 7 || asked === 30 ? asked : 1
  const answer = useResource<Overview>('/overview', { interval: 30_000, query: { days } })
  const list = useResource<MonitorList>(monitoring ? '/monitors' : null, { interval: 10_000 })
  const alerts = useResource<{ alerts: Alert[] }>(alerted ? '/alerts' : null, { interval: 10_000, query: { state: 'firing' } })
  const vault = useResource<VaultReport>(me.features.vault && me.kind === 'person' ? '/vault/reports' : null, { interval: 300_000 })
  // the last range stays on the page until the next one is there
  const [kept, keep] = useState<Overview>()
  useEffect(() => { if (answer.data) keep(answer.data) }, [answer.data])
  const data = answer.data ?? kept

  const header = (
    <PageHeader title={t('Overview')} actions={
      <div className="segmented-choice" role="radiogroup" aria-label={t('Range')}>
        {ranges.map(([n, name]) => <label key={n}><input type="radio" name="range" checked={days === n} onChange={() => setQuery({ days: n === 1 ? null : String(n) })} />{t(name)}</label>)}
      </div>
    } />
  )
  if (answer.error && !data) return <div className="page-stack overview">{header}<p className="operation-error" role="alert">{errorText(answer.error)}</p></div>
  if (!data || (monitoring && !list.data && !list.error)) return <div className="page-stack overview">{header}<SkeletonRows rows={8} /></div>
  if (!data.monitors_total && !data.machines?.total && !data.attention?.length && !vault.data) return <div className="page-stack"><EmptyState icon="layout-dashboard" title={t('Welcome, {name}', { name: me.display_name || me.name })} /></div>

  const f = data.figures
  const kinds = ([
    ['sessions', t('Sessions'), f.sessions, listOf('/sessions', { state: 'ended' }), t('View sessions')],
    ['commands', t('Commands'), f.commands, listOf('/commands'), t('View commands')],
    ['transfers', t('File transfers'), f.transfers, listOf('/file-transfers'), t('View file transfers')],
    ['jobs', t('Jobs'), f.jobs, listOf('/jobs'), t('View execution history')],
  ] as const).flatMap(([key, label, figure, to, more]): Kind[] => (figure ? [{ key, label, figure, to, more }] : []))
  // who can reach no machine and has been on none is shown nothing of the bastion, rather than noughts
  const bastion = kinds.length > 0 && (!!data.machines?.total || kinds.some(k => k.figure.value))
  const alerting = list.data?.alerting
  const handle = <ToHandle down={(list.data?.monitors ?? []).filter(m => m.state.status === 'down' || m.state.status === 'degraded')} alerts={alerts.data?.alerts ?? []} rows={data.attention ?? []} vault={vault.data} />
  return (
    <div className="page-stack overview" aria-busy={!answer.data || undefined}>
      {header}
      {alerting && !alerting.ready && (
        <p className="callout callout-warning" role="status">
          <Icon name="triangle-alert" size="xs" /> {t('Alerts may not reach people: {why}', { why: (alerting.not_ready ?? []).map(w => (readinessWords.includes(w) ? t(w) : w)).join('; ') })}
        </p>
      )}
      <FirstSteps />
      {bastion ? (
        <div className="ov-main">
          <div>
            <Activity kinds={kinds} time={inRange[days]} from={Date.parse(data.from)} to={Date.parse(data.to)} bucket={data.bucket_seconds * 1000} />
            <div className="ov-pair">
              <Ranking title={t('Most active users')} rows={(data.people?.top ?? []).map(p => ({ ...p, key: p.name, to: listOf('/sessions', { state: 'ended', actor: p.name })(inRange[days]), label: <Who name={p.name} kind={p.kind} /> }))} />
              <Ranking title={t('Most used machines')} rows={(data.machines?.top ?? []).map(m => ({ ...m, key: m.name, to: '/machines/' + encodeURIComponent(m.name), label: <b>{m.name}</b> }))} />
            </div>
          </div>
          <aside>
            {handle}
            {data.online && <Online rows={data.online} />}
          </aside>
        </div>
      ) : handle}
      <Strip figures={f} time={inRange[days]} />
    </div>
  )
}

function Part({ title, to, count, none, children }: { title: string; to?: string; count?: number; none?: string | false; children?: ReactNode }) {
  const { format } = useI18n()
  return (
    <section className="ov-part">
      <h2>{to ? <Link href={href(to)}>{title}</Link> : title}{!!count && <small>{format.number(count)}</small>}</h2>
      {none ? <p className="ov-none">{none}</p> : children}
    </section>
  )
}

const attentionKinds: Record<string, { icon: string; to: (a: Attention) => string }> = {
  certificate: { icon: 'shield-check', to: a => '/monitors/' + encodeURIComponent(a.id) },
  domain: { icon: 'globe', to: a => '/monitors/' + encodeURIComponent(a.id) },
  machine: { icon: 'server', to: a => '/machines/' + encodeURIComponent(a.id) },
  job: { icon: 'calendar-clock', to: a => (a.status === 'refused' ? '/job-schedules/' : '/jobs/') + encodeURIComponent(a.id) },
  rule: { icon: 'wand', to: a => '/self-healing?rule=' + encodeURIComponent(a.id) },
  location: { icon: 'map-pin', to: a => '/locations/' + encodeURIComponent(a.id) },
  token: { icon: 'key-round', to: () => '/tokens' },
  maintenance: { icon: 'wrench', to: () => '/maintenance' },
  input: { icon: 'key-round', to: a => '/inputs/' + encodeURIComponent(a.id) },
  access: { icon: 'shield', to: a => '/access-requests/' + encodeURIComponent(a.id) },
  unheard: { icon: 'bell', to: a => (a.status === 'monitor' ? '/monitors/' + encodeURIComponent(a.id) : '/notifications') },
  channel: { icon: 'bell', to: a => '/notifications/' + encodeURIComponent(a.id) },
}

// asks is whether someone asks for something: a value, or access. What they ask for is the row's name.
const asks = (a: Attention) => a.kind === 'input' || a.kind === 'access'

// ToHandle is what is wrong now, of all three functions, and what will be if nobody sees to it, the most urgent
// first; the passwords at risk are one line each kind, and listed in the vault's report.
function ToHandle({ down, alerts, rows, vault }: { down: MonitorList['monitors']; alerts: Alert[]; rows: Attention[]; vault?: VaultReport }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const [all, setAll] = useState(false)
  const lasting = (since: string) => format.duration(rounded(Math.max(minute, Date.now() - Date.parse(since))))
  const text = (a: Attention) => {
    const left = a.days ?? 0
    if (a.kind === 'certificate') return left < 0 ? t('Certificate expired') : t('Certificate expires in {count} days', { count: left })
    if (a.kind === 'domain') return left < 0 ? t('Domain expired') : t('Domain expires in {count} days', { count: left })
    if (a.kind === 'token') return left < 0 ? t('Token expired') : t('Token expires in {count} days', { count: left })
    if (a.kind === 'machine') return checkName(t, a.status ?? '')
    if (a.kind === 'job') return a.status === 'refused' ? t('Cannot run') : t('Job failed')
    if (a.kind === 'rule') return a.status === 'failing' ? t('Runs keep failing') : t('Cannot run')
    if (a.kind === 'location') return a.status === 'expired' ? t('Machine expired') : t('Probe offline')
    if (a.kind === 'unheard') return a.status === 'monitor' ? t('Critical alerts reach nobody') : t('Reach nobody')
    if (a.kind === 'channel') return a.status === 'recipients' ? t('Not reached in Feishu') : t('Keeps failing')
    if (a.kind === 'input') return t('{who} asks for a value', { who: called(a.name) })
    if (a.kind === 'access') return t('{who} requests access', { who: called(a.name) })
    return t('Maintenance')
  }
  const now = (a: Attention) => a.kind === 'machine' || a.kind === 'location' || a.kind === 'job' || a.kind === 'rule' || a.kind === 'unheard' || a.kind === 'channel'
  const lines: { key: string; to: string; icon: string; name: string; text: string; tone?: 'danger' | 'warning'; at?: string }[] = [
    ...down.map(m => {
      const alert = alerts.find(a => isOwnAlert(a) && a.service === m.id)
      return { key: 'm' + m.id, to: alert ? '/alerts/' + encodeURIComponent(alert.id) : '/monitors/' + encodeURIComponent(m.id), icon: 'activity', name: m.name, text: reasonText(t, m.state.reason, m.state) || t('Down'), tone: 'danger' as const, at: m.state.since && lasting(m.state.since) }
    }),
    // (Beacon's own alert is its monitor's, and stays open a moment after the monitor is up again)
    ...alerts.filter(a => !isOwnAlert(a)).map(a => ({ key: 'a' + a.id, to: '/alerts/' + encodeURIComponent(a.id), icon: 'triangle-alert', name: a.title, text: t('Alerting'), tone: 'danger' as const, at: lasting(a.starts_at) })),
    // (a location's own alert says why it is silent)
    ...rows.filter(a => a.kind !== 'location' || !alerts.some(x => x.service === a.id || x.service === 'probe-' + a.id)).map(a => ({
      key: a.kind + a.id, to: attentionKinds[a.kind]?.to(a) ?? '/', icon: attentionKinds[a.kind]?.icon ?? 'triangle-alert', name: a.kind === 'unheard' && a.status !== 'monitor' ? t('Critical alerts') : asks(a) ? a.status ?? '' : a.name, text: text(a),
      tone: a.kind === 'maintenance' || asks(a) ? undefined : now(a) || (a.days ?? 99) < 7 ? 'danger' as const : 'warning' as const,
      at: (a.kind === 'maintenance' || asks(a)) && a.at ? format.relative(a.at) : undefined,
    })),
    ...(vault ? [
      ['exposed', t('Exposed'), vault.exposed?.length ?? 0], ['weak', t('Weak passwords'), vault.weak.length], ['reused', t('Reused'), vault.reused.reduce((n, g) => n + g.count, 0)],
    ] as [string, string, number][] : []).filter(([, , n]) => n).map(([key, name, n]) => ({ key, to: '/vault/reports', icon: 'lock', name, text: n === 1 ? t('1 item') : t('{count} items', { count: n }), tone: 'warning' as const })),
  ]
  // That nobody is told of the rest comes before it.
  lines.sort((a, b) => Number(b.key.startsWith('unheard')) - Number(a.key.startsWith('unheard')))
  return (
    <Part title={t('To handle')} count={lines.length} none={!lines.length && t('Nothing to handle')}>
      <ul className="ov-list">
        {(all ? lines : lines.slice(0, listed)).map(l => (
          <li key={l.key}>
            <Link href={href(l.to)}>
              <span className="ov-mark" data-tone={l.tone}><Icon name={l.icon} size="sm" /></span>
              <span className="ov-what"><b>{l.name}</b><small data-tone={l.tone}>{l.text}</small></span>
              {l.at && <time>{l.at}</time>}
            </Link>
          </li>
        ))}
      </ul>
      {lines.length > listed && <button type="button" className="link-button ov-more" aria-expanded={all} onClick={() => setAll(!all)}>{all ? t('Fold') : t('Show all {count}', { count: lines.length })}</button>}
    </Part>
  )
}

// Online is who is on which machine now.
function Online({ rows }: { rows: NonNullable<Overview['online']> }) {
  const { t, format } = useI18n()
  return (
    <Part title={t('Live sessions')} to="/sessions" count={rows.length} none={!rows.length && t('No live sessions')}>
      <ul className="ov-list">
        {rows.slice(0, listed).map(s => (
          <li key={s.id}>
            <Link href={href('/sessions/' + encodeURIComponent(s.id))}>
              <Who name={s.actor} />
              <b>{s.machine}</b>
              <time dateTime={s.started} title={format.dateTime(s.started)}>{format.duration(rounded(Math.max(minute, Date.now() - Date.parse(s.started))))}</time>
            </Link>
          </li>
        ))}
      </ul>
    </Part>
  )
}

function Ranking({ title, rows }: { title: string; rows: (Use & { key: string; to: string; label: ReactNode })[] }) {
  const { t, format } = useI18n()
  const sum = (r: Use) => (r.sessions ?? 0) + (r.commands ?? 0)
  const most = Math.max(1, ...rows.map(sum))
  return (
    <Part title={title} none={!rows.length && t('No sessions')}>
      <div className="ov-rank">
        <p><span>{t('Sessions')}</span><span>{t('Commands')}</span></p>
        <ol>
          {rows.slice(0, 6).map(r => (
            <li key={r.key}>
              <Link href={href(r.to)}>
                <span className="ov-rank-name">{r.label}</span><i aria-hidden="true"><i style={{ width: `${(sum(r) / most) * 100}%` }} /></i><span>{r.sessions === undefined ? '–' : format.number(r.sessions)}</span><span>{r.commands === undefined ? '–' : format.number(r.commands)}</span>
              </Link>
            </li>
          ))}
        </ol>
      </div>
    </Part>
  )
}

// Strip is monitoring and the sign-ins in a line of numbers at the end.
function Strip({ figures: f, time }: { figures: Figures; time: Query }) {
  const { t, format } = useI18n()
  const count = (n: number) => format.number(Math.round(n))
  const cells = [
    { key: 'uptime', label: t('Uptime'), figure: f.uptime, to: '/monitors', text: (n: number) => format.number(n, { maximumFractionDigits: 2 }), unit: '%', better: 1 },
    { key: 'outages', label: t('Outages'), figure: f.outages, to: '/alerts', text: count, unit: '', better: -1 },
    { key: 'failures', label: t('Failed sign-ins'), figure: f.sign_in_failures, to: listOf('/sign-ins')(time), text: count, unit: '', better: -1 },
  ].filter(c => c.figure && c.figure.value !== null)
  if (!cells.length) return null
  return (
    <div className="ov-strip">
      {cells.map(({ key, label, figure, to, text, unit, better }) => {
        const { value, previous } = figure!
        const change = previous === null ? 0 : value! - previous
        const said = text(Math.abs(change))
        return (
          <Link key={key} href={href(to)}>
            <span className="ov-label">{label}</span>
            <strong>{text(value!)}{unit && <small>{unit}</small>}</strong>
            {!!change && said !== text(0) && (
              <span className="ov-change" data-good={String(change * better > 0)} title={t('Before: {value}', { value: text(previous!) })}>{change > 0 ? '↑' : '↓'} {said}</span>
            )}
          </Link>
        )
      })}
    </div>
  )
}
