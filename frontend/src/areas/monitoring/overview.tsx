// Overview: the console's first page. How many monitors are up, down, paused or in maintenance, what
// is firing and who has it, the latest changes of state, maintenance in force or planned, and whether
// the way to people is ready. REST: /monitors (counts, maintenance, alerting), /alerts, /monitors/events.
import type { MouseEvent } from 'react'
import { Icon } from '../../icons'
import { useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { EmptyState, PageHeader, SkeletonRows, StatCard } from '../../ui'
import type { Alert } from './alerts'
import { describe } from './maintenance'
import { EventList } from './monitors'
import { severityTone, severityWords } from './shared'
import type { MonitorEvent, MonitorList } from './shared'

export function OverviewPage() {
  const { t, format } = useI18n()
  const me = useMe()
  const reads = useCan('status:read|config:write')
  const list = useResource<MonitorList>(reads ? '/monitors' : null, { interval: 15_000 })
  const alertsRead = useCan('status:read')
  const alerts = useResource<{ alerts: Alert[]; counts: Record<string, number> }>(alertsRead ? '/alerts' : null, { interval: 15_000 })
  const events = useResource<{ events: MonitorEvent[] }>(reads ? '/monitors/events' : null, { interval: 30_000, query: { limit: 15 } })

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
          <Icon name="triangle-alert" size="xs" /> {t('Alerts may not reach people: {why}', { why: (alerting.not_ready ?? []).join('; ') })}
        </p>
      )}
      {list.loading ? <SkeletonRows rows={2} /> : (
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
                    <a href={href('/alerts/' + encodeURIComponent(a.id))} onClick={go('/alerts/' + encodeURIComponent(a.id))}>{a.title}</a>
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
