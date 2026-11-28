import type { Label, OverviewData } from './api'
import { Empty, Feed, Loading, PageHeading, Signal } from './components'
import { Icon } from './icons'
import { Link } from './navigation'
import { useResource } from './resources'

export function Overview({ t }: { t: Label }) {
  const resource = useResource<OverviewData>('/overview')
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
        <Link className="kpi-card" data-tone={k.firingTone} href="/workspace/alerts?state=firing">
          <span className="kpi-label">{t('kpiFiringAlerts')}</span>
          <strong className="kpi-value">{k.firingAlerts}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.servicesTone} href="/workspace/monitors">
          <span className="kpi-label">{t('kpiHealthyServices')}</span>
          <strong className="kpi-value">{`${k.healthyServices} / ${k.totalServices}`}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.locationsTone} href="/workspace/monitors?tab=locations">
          <span className="kpi-label">{t('kpiProbeNodes')}</span>
          <strong className="kpi-value">{`${k.reportingLocations} / ${k.expectedLocations}`}</strong>
        </Link>
        <Link className="kpi-card" data-tone={k.machinesTone} href="/workspace/machines">
          <span className="kpi-label">{t('kpiMachines')}</span>
          <strong className="kpi-value">{`${k.onlineMachines} / ${k.totalMachines}`}</strong>
        </Link>
        <Link className="kpi-card" href="/workspace/sessions">
          <span className="kpi-label">{t('kpiSessionsToday')}</span>
          <strong className="kpi-value">{k.sessionsToday}</strong>
        </Link>
      </section>

      <div className="overview-grid">
        <section className="panel" aria-labelledby="attention-title">
          <div className="panel-head">
            <div className="panel-title-wrap">
              <h2 id="attention-title">{t('attention')}</h2>
              {queue.length > 0 && <span className="count-pill">{queue.length}</span>}
            </div>
            <Link className="text-action" href="/workspace/alerts">
              <span>{t('allAlerts')}</span>
              <Icon name="chevron-right" size="xs" />
            </Link>
          </div>
          {queue.length ? (
            <div className="table-scroll">
              <table className="queue-table">
                <thead>
                  <tr>
                    <th scope="col">{t('item')}</th>
                    <th scope="col">{t('state')}</th>
                    <th scope="col">{t('since')}</th>
                  </tr>
                </thead>
                <tbody>
                  {queue.map((item, idx) => (
                    <tr key={`${item.Href || item.Title}-${idx}`} className={item.Unclaimed ? 'unclaimed' : undefined}>
                      <td>
                        <Link className="row-title" href={item.Href}>{item.Title}</Link>
                        {item.Sub && <span className="row-sub">{item.Sub}</span>}
                      </td>
                      <td>
                        <div className="cell-signals">
                          <Signal tone={item.BadgeTone} pulse={item.BadgeTone === 'danger' && item.Unclaimed}>{item.Badge}</Signal>
                          {item.Silenced && <Signal>{t('silenced')}</Signal>}
                          {item.DeviceResponse && <Signal tone="warning">{item.DeviceResponse}</Signal>}
                        </div>
                        {item.Response && <span className="row-sub">{item.Response}</span>}
                      </td>
                      <td className="cell-when">{item.When}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <Empty icon="check-circle">{t('calm')}</Empty>
          )}
        </section>

        <aside className="rail-stack">
          {data.notifications?.length ? (
            <section className="panel" aria-labelledby="delivery-title">
              <div className="panel-head">
                <h2 id="delivery-title">{t('notifications')}</h2>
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

          <section className="panel" aria-labelledby="upcoming-title">
            <div className="panel-head">
              <h2 id="upcoming-title">{t('upcoming')}</h2>
            </div>
            <Feed rows={data.upcoming} empty={t('noUpcoming')} icon="clock" />
          </section>
        </aside>
      </div>

      <section className="activity-grid">
        <div className="panel">
          <div className="panel-head">
            <h2>{t('recentSessions')}</h2>
            <Link className="text-action" href="/workspace/sessions">
              <span>{t('sessions')}</span>
              <Icon name="chevron-right" size="xs" />
            </Link>
          </div>
          <Feed rows={data.sessions} empty={t('noSessions')} icon="terminal" />
        </div>
        <div className="panel">
          <div className="panel-head">
            <h2>{t('changes')}</h2>
            <Link className="text-action" href="/workspace/audit?tab=changes">
              <span>{t('audit')}</span>
              <Icon name="chevron-right" size="xs" />
            </Link>
          </div>
          <Feed rows={data.changes} empty={t('noChanges')} icon="history" />
        </div>
      </section>
    </div>
  )
}
