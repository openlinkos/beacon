import type { Label, OverviewData } from './api'
import { Empty, Feed, Loading, PageHeading, Signal } from './components'
import { Icon } from './icons'
import { Link } from './navigation'
import { useResource } from './resources'

function PanelLink({ href, label }: { href: string; label: string }) {
  return (
    <Link className="text-action" href={href}>
      <span>{label}</span>
      <Icon name="chevron-right" size="xs" />
    </Link>
  )
}

// The heading link of "needs attention" opens the list that holds what is listed, when it is all of one
// kind; each item links to where it is handled.
type OverviewPage = OverviewData & { queueLink: { Label: string; Href: string } | null }

export function Overview({ t }: { t: Label }) {
  const resource = useResource<OverviewPage>('/overview')
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />

  const k = data.kpis
  const queue = data.queue ?? []

  return (
    <div className="overview-stack">
      <PageHeading
        title={t('overview')}
        badge={<Signal tone={data.health.Tone} pulse={data.health.Tone === 'danger'}>{data.health.Title}</Signal>}
      />

      <section className="kpi-grid" aria-label={t('overview')}>
        <Link className="kpi-card" data-tone={k.firingTone} href="/workspace/alerts">
          <span className="kpi-label">{t('kpiFiring')}</span>
          <strong className="kpi-value">{k.firingAlerts}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.servicesTone} href="/workspace/monitors">
          <span className="kpi-label">{t('kpiHealthy')}</span>
          <strong className="kpi-value">{`${k.healthyServices} / ${k.totalServices}`}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.locationsTone} href="/workspace/locations">
          <span className="kpi-label">{t('kpiReporting')}</span>
          <strong className="kpi-value">{`${k.reportingLocations} / ${k.expectedLocations}`}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.machinesTone} href="/workspace/machines">
          <span className="kpi-label">{t('kpiOnline')}</span>
          <strong className="kpi-value">{`${k.onlineMachines} / ${k.totalMachines}`}</strong>
        </Link>
        <Link className="kpi-card" href="/workspace/sessions">
          <span className="kpi-label">{t('kpiSessions24h')}</span>
          <strong className="kpi-value">{k.sessionsToday}</strong>
        </Link>
      </section>

      <div className="overview-grid">
        <section className="panel" aria-labelledby="attention-title">
          <div className="panel-head">
            <div className="panel-title-wrap">
              <h2 id="attention-title">{t('needsAttention')}</h2>
              {queue.length > 0 && <span className="count-pill">{queue.length}</span>}
            </div>
            {data.queueLink && <PanelLink href={data.queueLink.Href} label={data.queueLink.Label} />}
          </div>
          {queue.length ? (
            <ul className="attention-list">
              {queue.map((item, idx) => (
                <li key={`${item.Href || item.Title}-${idx}`} className={item.Unclaimed ? 'unclaimed' : undefined}>
                  <div className="attention-main">
                    <Link className="row-title" href={item.Href}>{item.Title}</Link>
                    {item.Sub && <span className="row-sub">{item.Sub}</span>}
                    {item.Response && <span className="row-sub">{item.Response}</span>}
                  </div>
                  <div className="attention-aside">
                    <div className="cell-signals">
                      <Signal tone={item.BadgeTone} pulse={item.BadgeTone === 'danger' && item.Unclaimed}>{item.Badge}</Signal>
                      {item.Silenced && <Signal>{t('silenced')}</Signal>}
                      {item.DeviceResponse && <Signal tone="warning">{item.DeviceResponse}</Signal>}
                    </div>
                    {item.When && <span className="cell-when">{item.When}</span>}
                  </div>
                </li>
              ))}
            </ul>
          ) : (
            <Empty icon="check-circle">{t('calm')}</Empty>
          )}
        </section>

        <aside className="rail-stack">
          {data.notifications?.length ? (
            <section className="panel" aria-labelledby="delivery-title">
              <div className="panel-head">
                <h2 id="delivery-title">{t('criticalNotifications')}</h2>
              </div>
              <ul className="delivery-list">
                {data.notifications.map(row => (
                  <li key={row.Channel}>
                    <div>
                      <strong>{row.Channel}</strong>
                      {row.Schedule && <span>{row.Schedule}</span>}
                    </div>
                    <div className="delivery-result">
                      <Signal tone={row.Tone}>{row.Result}</Signal>
                      {row.At && <span>{row.At}</span>}
                      {row.Href && <Link href={row.Href}>{row.OpenLabel}</Link>}
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}

          <section className="panel" aria-labelledby="maintenance-title">
            <div className="panel-head">
              <h2 id="maintenance-title">{t('maintenance')}</h2>
              <PanelLink href="/workspace/maintenance" label={t('viewAll')} />
            </div>
            <Feed rows={data.maintenance} empty={t('noMaintenanceSoon')} icon="calendar-clock" />
          </section>

          <section className="panel" aria-labelledby="expiring-title">
            <div className="panel-head">
              <h2 id="expiring-title">{t('expiringResources')}</h2>
              <PanelLink href="/workspace/monitors?type=expiring" label={t('viewAll')} />
            </div>
            <Feed rows={data.expiring} empty={t('noExpiringSoon')} icon="clock" />
          </section>
        </aside>
      </div>

      <section className="activity-grid">
        <div className="panel">
          <div className="panel-head">
            <h2>{t('latestSessions')}</h2>
            <PanelLink href="/workspace/sessions" label={t('viewAll')} />
          </div>
          <Feed rows={data.sessions} empty={t('noSessions')} icon="terminal" />
        </div>
        <div className="panel">
          <div className="panel-head">
            <h2>{t('latestChanges')}</h2>
            <PanelLink href="/workspace/changes" label={t('viewAll')} />
          </div>
          <Feed rows={data.changes} empty={t('noChanges')} icon="history" />
        </div>
      </section>
    </div>
  )
}
