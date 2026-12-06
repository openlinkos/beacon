// Overview: the console's first page, across the three products. How many monitors are up, down, paused
// or in maintenance, what is firing and who has it, the latest changes of state, maintenance in force or
// planned, and whether the way to people is ready; the machines and who is on them now; the vault's
// health. REST: /monitors (counts, maintenance, alerting), /alerts, /monitors/events, /machines,
// /sessions?state=live, /vault/reports.
import type { MouseEvent } from 'react'
import { Icon } from '../../icons'
import { useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { EmptyState, PageHeader, SkeletonRows, StatCard } from '../../ui'
import { alertTitle } from './alerts'
import type { Alert } from './alerts'
import { describe } from './maintenance'
import { EventList } from './monitors'
import { severityTone, severityWords } from './shared'
import type { MonitorEvent, MonitorList } from './shared'

// readinessWords are the reasons Beacon gives when alerts may not reach people (bridge.Ready), so that
// they are shown in the person's language.
const readinessWords = [
  msg('no Watchdog from the rule engine since start'),
  msg('the Watchdog from the rule engine stopped'),
  msg('the Feishu long connection is down'),
  msg('a Feishu API call failed in the last 10 minutes'),
  msg('the Feishu API budget for this month is used up'),
  msg('the notification webhook has a failed delivery waiting to retry'),
  msg('Slack has a failed delivery waiting to retry'),
]

export function OverviewPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const reads = useCan('status:read|config:write')
  const canAdd = useCan('config:write')
  const list = useResource<MonitorList>(reads ? '/monitors' : null, { interval: 15_000 })
  const alertsRead = useCan('status:read')
  const alerts = useResource<{ alerts: Alert[]; counts: Record<string, number> }>(alertsRead ? '/alerts' : null, { interval: 15_000 })
  const events = useResource<{ events: MonitorEvent[] }>(reads ? '/monitors/events' : null, { interval: 30_000, query: { limit: 15 } })
  const machinesRead = useCan('status:read|machines:ssh')
  const machines = useResource<{ machines: OverviewMachine[] }>(machinesRead ? '/machines' : null, { interval: 30_000 })
  const live = useResource<{ sessions: OverviewSession[] }>(machinesRead ? '/sessions' : null, { interval: 15_000, query: { state: 'live', limit: 6 } })
  const vaultOn = me.features.vault && me.kind === 'person'
  const report = useResource<OverviewReport>(vaultOn ? '/vault/reports' : null, { interval: 300_000 })

  if (!reads) {
    return (
      <div className="page-stack">
        <PageHeader title={t('Overview')} />
        <EmptyState icon="layout-dashboard" title={t('Welcome, {name}', { name: me.display_name || me.name })}>
          {t('Your role does not include reading the monitors. The menu shows what you can use.')}
        </EmptyState>
      </div>
    )
  }

  const c = list.data?.counts ?? {}
  const down = (c.down ?? 0) + (c.degraded ?? 0)
  const names = new Map((list.data?.monitors ?? []).map(m => [m.id, m.name]))
  const firing = alerts.data?.alerts ?? []
  const alerting = list.data?.alerting
  const go = (path: string) => (e: MouseEvent) => { e.preventDefault(); navigate(href(path)) }
  const now = Date.now()
  const maintenance = list.data?.maintenance ?? []

  return (
    <div className="page-stack mon-overview">
      <PageHeader title={t('Overview')} />
      {alerting && !alerting.ready && (
        <p className="callout callout-warning" role="status">
          <Icon name="triangle-alert" size="xs" /> {t('Alerts may not reach people: {why}', { why: (alerting.not_ready ?? []).map(w => (readinessWords.includes(w) ? t(w) : w)).join('; ') })}
        </p>
      )}
      {list.loading ? <SkeletonRows rows={2} /> : list.data?.total === 0 ? (
        <EmptyState icon="activity" title={t('No monitors yet')} action={canAdd && (
          <button type="button" className="button primary" onClick={() => navigate(href('/monitors/new'))}>
            <Icon name="plus" size="xs" />
            <span>{t('Add monitor')}</span>
          </button>
        )}>
          {t('A monitor checks a website, a port, a name or a job from every probe location, and alerts when they agree it is down.')}
        </EmptyState>
      ) : (
        <div className="stat-row">
          <StatCard label={t('Up')} value={c.up ?? 0} tone="success" />
          <StatCard label={t('Down')} value={down} tone={down ? 'danger' : undefined} />
          <StatCard label={t('Pending')} value={c.pending ?? 0} tone={c.pending ? 'warning' : undefined} />
          <StatCard label={t('Maintenance')} value={c.maintenance ?? 0} />
          <StatCard label={t('Paused')} value={c.paused ?? 0} />
          <StatCard label={t('Unacknowledged')} value={alerts.data?.counts.unacknowledged ?? 0} tone={alerts.data?.counts.unacknowledged ? 'danger' : undefined} />
        </div>
      )}
      <div className="mon-two">
        <section className="mon-card">
          <div className="mon-card-head">
            <h2 className="mon-section-title">{t('Firing')}</h2>
            <a href={href('/alerts')} onClick={go('/alerts')}>{t('All alerts')}</a>
          </div>
          {firing.length === 0
            ? <p className="muted-text"><Icon name="check-circle" size="xs" /> {t('Nothing is firing.')}</p>
            : (
              <ul className="mon-plain mon-firing">
                {firing.slice(0, 8).map(a => (
                  <li key={a.id}>
                    <span className="mon-pill" data-tone={severityTone(a.severity)}>{t(severityWords[a.severity] ?? a.severity)}</span>
                    <a href={href('/alerts/' + encodeURIComponent(a.id))} onClick={go('/alerts/' + encodeURIComponent(a.id))}>{alertTitle(t, a)}</a>
                    <small className="muted-text">
                      {format.relative(a.starts_at)}{a.ack ? ' · ' + t('Acknowledged by {who}', { who: a.ack.by }) : ''}
                    </small>
                  </li>
                ))}
              </ul>
            )}
        </section>
        <section className="mon-card">
          <div className="mon-card-head">
            <h2 className="mon-section-title">{t('Maintenance')}</h2>
            <a href={href('/maintenance')} onClick={go('/maintenance')}>{t('All maintenance')}</a>
          </div>
          {maintenance.length === 0
            ? <p className="muted-text">{t('No maintenance in force or planned.')}</p>
            : (
              <ul className="mon-plain">
                {maintenance.slice(0, 6).map(w => (
                  <li key={w.id}>
                    <Icon name="wrench" size="xs" /> <strong>{w.title}</strong>
                    <small className="muted-text">
                      {' '}{w.schedule && w.schedule.strategy !== 'once' ? describe(t, w) : new Date(w.starts_at).getTime() <= now ? t('in progress') : format.dateTime(w.starts_at)} · {w.services.map(s => names.get(s) ?? s).join(', ')}
                    </small>
                  </li>
                ))}
              </ul>
            )}
        </section>
      </div>
      {(machinesRead || vaultOn) && (
        <div className="mon-two">
          {machinesRead && (
            <section className="mon-card">
              <div className="mon-card-head">
                <h2 className="mon-section-title">{t('Machines')}</h2>
                <a href={href('/machines')} onClick={go('/machines')}>{t('All machines')}</a>
              </div>
              <p className="muted-text">
                {t('{count} machines', { count: machines.data?.machines.length ?? 0 })}
                {offline(machines.data?.machines) > 0 && <> · <span className="text-danger">{t('{count} behind NAT not connected', { count: offline(machines.data?.machines) })}</span></>}
              </p>
              {(live.data?.sessions ?? []).length === 0
                ? <p className="muted-text">{t('Nobody is on a machine now.')}</p>
                : (
                  <ul className="mon-plain">
                    {(live.data?.sessions ?? []).map(x => (
                      <li key={x.id}>
                        <span className="mon-pill" data-tone="success">{t('Live')}</span>
                        <a href={href('/sessions/' + encodeURIComponent(x.id) + '/live')} onClick={go('/sessions/' + encodeURIComponent(x.id) + '/live')}>
                          {(x.principal || x.agent) + ' → ' + x.machine}
                        </a>
                        <small className="muted-text">{format.relative(x.started)}</small>
                      </li>
                    ))}
                  </ul>
                )}
            </section>
          )}
          {vaultOn && (
            <section className="mon-card">
              <div className="mon-card-head">
                <h2 className="mon-section-title">{t('Vault')}</h2>
                <a href={href('/vault/reports')} onClick={go('/vault/reports')}>{t('Reports')}</a>
              </div>
              {report.data ? (
                <div className="stat-row">
                  <StatCard label={t('Passwords checked')} value={report.data.checked} />
                  <StatCard label={t('Weak')} value={report.data.weak.length} tone={report.data.weak.length ? 'danger' : 'success'} />
                  <StatCard label={t('Reused')} value={report.data.reused.reduce((n, g) => n + g.count, 0)} tone={report.data.reused.length ? 'warning' : 'success'} />
                </div>
              ) : <p className="muted-text">{report.error ? t('The vault\'s health is not available.') : t('Loading…')}</p>}
            </section>
          )}
        </div>
      )}
      <section className="mon-card">
        <div className="mon-card-head">
          <h2 className="mon-section-title">{t('Latest changes')}</h2>
          <a href={href('/monitors')} onClick={go('/monitors')}>{t('All monitors')}</a>
        </div>
        <EventList events={events.data?.events} names={names} format={format} />
      </section>
    </div>
  )
}

type OverviewMachine = { name: string; connector?: boolean; connected?: boolean }
type OverviewSession = { id: string; agent: string; principal?: string; machine: string; started: string }
type OverviewReport = { checked: number; weak: unknown[]; reused: { count: number }[] }

// offline counts the machines behind NAT whose connector is not connected now.
function offline(machines: OverviewMachine[] | undefined): number {
  return (machines ?? []).filter(m => m.connector && !m.connected).length
}
