// Monitoring: monitors, alerts, status pages, maintenance and probe locations. The alert pages here are
// the older ones until the monitoring area moves them onto the REST API.
import { Alerts, IncidentDetailView, IncidentsView, SilencesView } from '../../alerts'
import { Incident } from '../../incident'
import { legacy, search, useLegacyCount } from '../../legacy'
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'

function AlertsCount() {
  const n = useLegacyCount('alerts')
  return n ? <span className="nav-count" data-tone="danger">{n}</span> : null
}

export const monitoring: Area = {
  id: 'monitoring',
  nav: [{
    group: 'monitoring',
    items: [
      { key: 'alerts', label: msg('Alerts'), path: '/alerts', icon: 'triangle-alert', badge: AlertsCount },
      // Until Alerts shows resolved and silenced alerts as views of its own.
      { key: 'incidents', label: msg('Incident history'), path: '/incidents', icon: 'history', scope: 'status:read' },
      { key: 'silences', label: msg('Silences'), path: '/silences', icon: 'timer', scope: 'status:read' },
    ],
  }],
  routes: [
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
  ],
}
