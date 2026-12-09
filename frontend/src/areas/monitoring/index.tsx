// Monitoring: monitors, alerts, silences, status pages, maintenance, probe locations, Docker hosts and notification
// channels, and the overview, all on the REST API (/api/v1). Each page's module says what it shows.
import { api, useResource } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import { AlertPage, AlertsPage, alertTitle } from './alerts'
import type { Alert } from './alerts'
import { DockerHostsPage } from './docker-hosts'
import { LocationsPage } from './locations'
import { MaintenancePage } from './maintenance'
import { MonitorFormPage } from './monitor-form'
import { MonitorsPage } from './monitors'
import { NotificationsPage } from './notifications'
import { OverviewPage } from './overview'
import { SilencesPage } from './silences'
import { StatusPageEditor, StatusPagesPage } from './status-pages'
import type { MonitorList } from './shared'

function AlertsCount() {
  const r = useResource<{ counts: Record<string, number> }>('/alerts', { interval: 30_000, query: { limit: 1 } })
  const n = r.data?.counts.firing ?? 0
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

function DownCount() {
  const r = useResource<MonitorList>('/monitors', { interval: 30_000 })
  const n = (r.data?.counts.down ?? 0) + (r.data?.counts.degraded ?? 0)
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

export const monitoring: Area = {
  id: 'monitoring',
  nav: [{
    group: 'monitoring',
    items: [
      { key: 'monitors', label: msg('Monitors'), path: '/monitors', icon: 'activity', scope: 'status:read|config:write', badge: DownCount },
      { key: 'alerts', label: msg('Alerts'), path: '/alerts', icon: 'triangle-alert', scope: 'status:read', badge: AlertsCount },
      { key: 'silences', label: msg('Silences'), path: '/silences', icon: 'timer', scope: 'status:read' },
      { key: 'status-pages', label: msg('Status pages'), path: '/status-pages', icon: 'globe', scope: 'status:read|config:write' },
      { key: 'maintenance', label: msg('Maintenance'), path: '/maintenance', icon: 'wrench', scope: 'status:read' },
      { key: 'locations', label: msg('Probe locations'), path: '/locations', icon: 'map-pin', scope: 'status:read|config:write' },
      { key: 'docker-hosts', label: msg('Docker hosts'), path: '/docker-hosts', icon: 'container', scope: 'status:read|config:write' },
      { key: 'notifications', label: msg('Notification channels'), path: '/notifications', icon: 'bell', scope: 'status:read|config:write' },
    ],
  }],
  routes: [
    { path: '/', render: () => <OverviewPage /> },
    { path: '/monitors', scope: 'status:read|config:write', render: ({ query }) => <MonitorsPage query={query} /> },
    { path: '/monitors/new', scope: 'config:write', render: () => <MonitorFormPage /> },
    { path: '/monitors/:id/edit', scope: 'config:write', render: ({ params }) => <MonitorFormPage id={params.id} /> },
    { path: '/monitors/:id', scope: 'status:read|config:write', render: ({ params, query }) => <MonitorsPage selected={params.id} query={query} /> },
    { path: '/alerts', scope: 'status:read', render: ({ query }) => <AlertsPage query={query} /> },
    { path: '/alerts/:id/episodes/:episode', scope: 'status:read', render: ({ params }) => <AlertPage key={params.id + params.episode} id={params.id} episode={params.episode} /> },
    { path: '/alerts/:id', scope: 'status:read', render: ({ params }) => <AlertPage key={params.id} id={params.id} /> },
    { path: '/silences', scope: 'status:read', render: () => <SilencesPage /> },
    { path: '/status-pages', scope: 'status:read|config:write', render: () => <StatusPagesPage /> },
    { path: '/status-pages/:name', scope: 'status:read|config:write', render: ({ params }) => <StatusPageEditor key={params.name} name={params.name} /> },
    { path: '/maintenance', scope: 'status:read', render: () => <MaintenancePage /> },
    { path: '/locations', scope: 'status:read|config:write', render: () => <LocationsPage /> },
    { path: '/locations/:id', scope: 'status:read|config:write', render: ({ params }) => <LocationsPage selected={params.id} /> },
    { path: '/docker-hosts', scope: 'status:read|config:write', render: () => <DockerHostsPage /> },
    { path: '/docker-hosts/:name', scope: 'status:read|config:write', render: ({ params }) => <DockerHostsPage selected={params.name} /> },
    { path: '/notifications', scope: 'status:read|config:write', render: () => <NotificationsPage /> },
    { path: '/notifications/:id', scope: 'status:read|config:write', render: ({ params }) => <NotificationsPage selected={params.id} /> },
  ],
  redirects: [
    { from: '/incidents', to: '/alerts?view=resolved' },
    { from: '/incidents/:id', to: '/alerts?view=resolved' },
    { from: '/checks/:id', to: '/monitors/:id' },
    { from: '/probes', to: '/locations' },
    { from: '/settings/notifications', to: '/notifications' },
  ],
  palette: [{
    id: 'monitors',
    scope: 'status:read|config:write',
    search: async (q, { t, signal }) => (await api.get<MonitorList>('/monitors', { signal, query: { q } })).monitors
      .slice(0, 12)
      .map(m => ({ id: m.id, label: m.name, sub: m.target || m.id, group: t('Monitors'), icon: 'activity', href: href('/monitors/' + encodeURIComponent(m.id)) })),
  }, {
    id: 'alerts',
    scope: 'status:read',
    search: async (q, { t, signal }) => (await api.get<{ alerts: Alert[] }>('/alerts', { signal, query: { state: 'all', q, limit: 12 } })).alerts
      .map(a => ({ id: a.id, label: alertTitle(t, a), sub: a.service, group: t('Alerts'), icon: 'triangle-alert', href: href('/alerts/' + encodeURIComponent(a.id)) })),
  }],
}
