// Monitoring: monitors, alerts, alert rules, silences, inhibit rules, status pages, maintenance, what an alert starts (healing rules) and whom it
// reaches (notification rules and channels), probe locations and Docker hosts, all on the REST API
// (/api/v1). Each page's module says what it shows.
import { api, useResource } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import { AlertRulesPage } from './alert-rules'
import { AlertsPage } from './alerts'
import type { Alert } from './alerts'
import { DashboardsPage } from './dashboards'
import { DockerHostsPage } from './docker-hosts'
import { InhibitRulesPage } from './inhibit-rules'
import { LocationsPage } from './locations'
import { MaintenancePage } from './maintenance'
import { MetricsQueryPage } from './metrics-query'
import { MonitorsPage } from './monitors'
import { NotificationRulesPage } from './notification-rules'
import { NotificationsPage } from './notifications'
import { SecurityEventsPage } from './security-events'
import { SelfHealingPage } from './self-healing'
import { OldSilenceAddress, SilencesPage } from './silences'
import { StatusPagesPage } from './status-pages'
import { typeMarks } from './shared'
import type { MonitorList } from './shared'

function AlertsCount() {
  const r = useResource<{ counts: Record<string, number> }>('/alerts', { interval: 30_000, query: { limit: 1 } })
  const n = r.data?.counts.firing ?? 0
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

// the metrics of machines: who may query them (GET /api/v1/metrics/query)
const metrics = 'metrics:read|status:read'

export const monitoring: Area = {
  id: 'monitoring',
  nav: [
    { key: 'monitors', label: msg('Monitors'), path: '/monitors', icon: 'activity', scope: 'status:read|config:write' },
    { key: 'dashboards', label: msg('Dashboards'), path: '/dashboards', icon: 'layout-dashboard', scope: metrics },
    { key: 'metrics-query', label: msg('Instant query'), path: '/metrics-query', icon: 'braces', scope: metrics },
    { key: 'alerts', label: msg('Alerts'), path: '/alerts', icon: 'triangle-alert', scope: 'status:read', badge: AlertsCount },
    { key: 'alert-rules', label: msg('Alert rules'), path: '/alert-rules', icon: 'scroll-text', scope: 'status:read|config:write' },
    { key: 'silences', label: msg('Silences'), path: '/silences', icon: 'timer', scope: 'status:read' },
    { key: 'inhibit-rules', label: msg('Inhibit rules'), path: '/inhibit-rules', icon: 'layers', scope: 'status:read' },
    { key: 'status-pages', label: msg('Status pages'), path: '/status-pages', icon: 'globe', scope: 'status:read|config:write' },
    { key: 'maintenance', label: msg('Maintenance'), path: '/maintenance', icon: 'wrench', scope: 'status:read' },
    { key: 'security-events', label: msg('Security events'), path: '/security-events', icon: 'shield', scope: 'sessions:read|machines:ssh' },
    { key: 'locations', label: msg('Probe locations'), path: '/locations', icon: 'map-pin', scope: 'config:write' },
    { key: 'docker-hosts', label: msg('Docker hosts'), path: '/docker-hosts', icon: 'container', scope: 'config:write' },
    { key: 'notifications', label: msg('Notification channels'), path: '/notifications', icon: 'bell', scope: 'config:write' },
    { key: 'notification-rules', label: msg('Notification rules'), path: '/notification-rules', icon: 'sliders', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
    { key: 'self-healing', label: msg('Self-healing'), path: '/self-healing', icon: 'wand', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
  ],
  routes: [
    { path: '/monitors', scope: 'status:read|config:write', render: ({ query }) => <MonitorsPage query={query} /> },
    { path: '/monitors/new', scope: 'config:write', render: ({ query }) => <MonitorsPage form query={query} /> },
    { path: '/monitors/:id/edit', scope: 'config:write', render: ({ params, query }) => <MonitorsPage form selected={params.id} query={query} /> },
    { path: '/monitors/:id', scope: 'status:read|config:write', render: ({ params, query }) => <MonitorsPage selected={params.id} query={query} /> },
    { path: '/dashboards', scope: metrics, render: () => <DashboardsPage /> },
    { path: '/metrics-query', scope: metrics, render: () => <MetricsQueryPage /> },
    { path: '/alerts', scope: 'status:read', render: ({ query }) => <AlertsPage query={query} /> },
    { path: '/alerts/silences/:silence', scope: 'status:read', render: ({ params }) => <OldSilenceAddress id={params.silence} /> },
    { path: '/alerts/:id/episodes/:episode', scope: 'status:read', render: ({ params, query }) => <AlertsPage query={query} selected={params.id} episode={params.episode} /> },
    { path: '/alerts/:id', scope: 'status:read', render: ({ params, query }) => <AlertsPage query={query} selected={params.id} /> },
    { path: '/alert-rules', scope: 'status:read|config:write', render: ({ query }) => <AlertRulesPage query={query} /> },
    { path: '/alert-rules/:id', scope: 'status:read|config:write', render: ({ params, query }) => <AlertRulesPage query={query} selected={params.id} /> },
    { path: '/silences', scope: 'status:read', render: ({ query }) => <SilencesPage query={query} /> },
    { path: '/silences/:id', scope: 'status:read', render: ({ params, query }) => <SilencesPage query={query} selected={params.id} /> },
    { path: '/inhibit-rules', scope: 'status:read', render: () => <InhibitRulesPage /> },
    { path: '/status-pages', scope: 'status:read|config:write', render: () => <StatusPagesPage /> },
    { path: '/status-pages/:name', scope: 'status:read|config:write', render: ({ params }) => <StatusPagesPage selected={params.name} /> },
    { path: '/maintenance', scope: 'status:read', render: ({ query }) => <MaintenancePage query={query} /> },
    { path: '/maintenance/:id', scope: 'status:read', render: ({ params, query }) => <MaintenancePage query={query} selected={params.id} /> },
    { path: '/security-events', scope: 'sessions:read|machines:ssh', render: () => <SecurityEventsPage /> },
    { path: '/locations', scope: 'status:read|config:write', render: () => <LocationsPage /> },
    { path: '/locations/:id', scope: 'status:read|config:write', render: ({ params }) => <LocationsPage selected={params.id} /> },
    { path: '/docker-hosts', scope: 'status:read|config:write', render: () => <DockerHostsPage /> },
    { path: '/docker-hosts/:name', scope: 'status:read|config:write', render: ({ params }) => <DockerHostsPage selected={params.name} /> },
    { path: '/notifications', scope: 'status:read|config:write', render: () => <NotificationsPage /> },
    { path: '/notifications/:id', scope: 'status:read|config:write', render: ({ params }) => <NotificationsPage selected={params.id} /> },
    { path: '/notification-rules', scope: 'config:write|accounts:write', render: () => <NotificationRulesPage /> },
    { path: '/self-healing', scope: 'config:write|accounts:write', render: () => <SelfHealingPage /> },
  ],
  palette: [{
    id: 'monitors',
    scope: 'status:read|config:write',
    search: async (q, { t, signal }) => (await api.get<MonitorList>('/monitors', { signal, query: { q } })).monitors
      .slice(0, 12)
      .map(m => ({ id: m.id, label: m.name, sub: m.target || m.id, group: t('Monitors'), icon: typeMarks[m.type]?.icon ?? 'activity', href: href('/monitors/' + encodeURIComponent(m.id)) })),
  }, {
    id: 'alerts',
    scope: 'status:read',
    search: async (q, { t, signal }) => (await api.get<{ alerts: Alert[] }>('/alerts', { signal, query: { state: 'all', q, limit: 12 } })).alerts
      .map(a => ({ id: a.id, label: a.title, sub: a.service, group: t('Alerts'), icon: 'triangle-alert', href: href('/alerts/' + encodeURIComponent(a.id)) })),
  }],
}
