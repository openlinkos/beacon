// Monitoring: monitors, alerts, status pages, maintenance and probe locations. The pages here are the
// older ones until the monitoring area moves them onto the REST API.
import { Alerts, IncidentDetailView, IncidentsView, SilencesView } from '../../alerts'
import { Incident } from '../../incident'
import { LocationsView, MonitorDetailView, MonitorsView } from '../../monitoring-view'
import { MaintenanceView, StatusPageDetailView, StatusPagesView } from '../../status-view'
import { jumpThings, legacy, search, useLegacyCount } from '../../legacy'
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'

function AlertsCount() {
  const n = useLegacyCount('alerts')
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

function MaintenanceCount() {
  const n = useLegacyCount('maintenance')
  return n ? <span className="nav-count">{n}</span> : null
}

export const monitoring: Area = {
  id: 'monitoring',
  nav: [{
    group: 'monitoring',
    items: [
      { key: 'monitors', label: msg('Monitors'), path: '/monitors', icon: 'activity', scope: 'status:read' },
      { key: 'alerts', label: msg('Alerts'), path: '/alerts', icon: 'triangle-alert', badge: AlertsCount },
      // Until Alerts shows resolved and silenced alerts as views of its own.
      { key: 'incidents', label: msg('Incident history'), path: '/incidents', icon: 'history', scope: 'status:read' },
      { key: 'silences', label: msg('Silences'), path: '/silences', icon: 'timer', scope: 'status:read' },
      { key: 'status-pages', label: msg('Status pages'), path: '/status-pages', icon: 'globe', scope: 'status:read' },
      { key: 'maintenance', label: msg('Maintenance'), path: '/maintenance', icon: 'calendar-clock', scope: 'status:read', badge: MaintenanceCount },
      { key: 'locations', label: msg('Probe locations'), path: '/locations', icon: 'radar', scope: 'status:read' },
    ],
  }],
  routes: [
    { path: '/monitors', render: legacy((l, ctx) => <MonitorsView key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    { path: '/monitors/:service', render: legacy((l, ctx) => <MonitorDetailView key={l.session.language + ctx.params.service} service={ctx.params.service} csrf={l.csrf} t={l.t} />) },
    { path: '/alerts', render: legacy((l, ctx) => <Alerts key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    {
      path: '/alerts/:id',
      render: legacy((l, ctx) => <Incident key={l.session.language + ctx.path} path={ctx.path + search(ctx)} hash={ctx.hash} t={l.t} csrf={l.csrf} />),
    },
    {
      path: '/alerts/:id/episodes/:episode',
      render: legacy((l, ctx) => <Incident key={l.session.language + ctx.path} path={ctx.path + search(ctx)} hash={ctx.hash} t={l.t} csrf={l.csrf} />),
    },
    { path: '/incidents', render: legacy((l, ctx) => <IncidentsView key={l.session.language + search(ctx)} query={search(ctx)} t={l.t} />) },
    { path: '/incidents/:id', render: legacy((l, ctx) => <IncidentDetailView key={l.session.language + ctx.params.id} id={ctx.params.id} t={l.t} />) },
    { path: '/silences', render: legacy(l => <SilencesView key={l.session.language} csrf={l.csrf} t={l.t} />) },
    { path: '/status-pages', render: legacy(l => <StatusPagesView key={l.session.language} csrf={l.csrf} t={l.t} />) },
    { path: '/status-pages/:name', render: legacy((l, ctx) => <StatusPageDetailView key={l.session.language + ctx.params.name} name={ctx.params.name} csrf={l.csrf} t={l.t} />) },
    { path: '/maintenance', render: legacy(l => <MaintenanceView key={l.session.language} csrf={l.csrf} t={l.t} />) },
    { path: '/locations', render: legacy(l => <LocationsView key={l.session.language} csrf={l.csrf} t={l.t} />) },
  ],
  palette: [{
    id: 'monitors',
    scope: 'status:read',
    search: async (q, { t }) => (await jumpThings())
      .filter(it => (it.kind === 'monitor' || it.kind === 'statusPage') && (it.name.toLowerCase().includes(q) || (it.sub ?? '').toLowerCase().includes(q)))
      .map(it => ({
        id: it.href,
        label: it.name,
        sub: it.sub,
        group: it.kind === 'monitor' ? t('Monitors') : t('Status pages'),
        icon: it.kind === 'monitor' ? 'activity' : 'globe',
        href: it.href,
      })),
  }],
}
