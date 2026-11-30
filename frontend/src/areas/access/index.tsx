// Machines: the machines people and agents reach, the browser terminal and the recorded sessions. The
// pages here are the older ones until the access area moves them onto the REST API.
import { MachineDetailView, MachinesView, SessionDetailView, SessionsView } from '../../machines-view'
import { TerminalPage } from '../../terminal-page'
import { jumpThings, legacy, search } from '../../legacy'
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'

export const access: Area = {
  id: 'access',
  nav: [{
    group: 'machines',
    items: [
      { key: 'machines', label: msg('Machines'), path: '/machines', icon: 'server', scope: 'status:read|machines:ssh' },
      { key: 'sessions', label: msg('Sessions'), path: '/sessions', icon: 'terminal', scope: 'status:read|machines:ssh' },
    ],
  }],
  routes: [
    { path: '/machines', render: legacy((l, ctx) => <MachinesView key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    { path: '/machines/:name/terminal', render: legacy((l, ctx) => <TerminalPage key={ctx.params.name} machine={ctx.params.name} csrf={l.csrf} />) },
    { path: '/machines/:name', render: legacy((l, ctx) => <MachineDetailView key={l.session.language + ctx.params.name} name={ctx.params.name} csrf={l.csrf} t={l.t} />) },
    { path: '/machines/:name/history', render: legacy((l, ctx) => <MachineDetailView key={l.session.language + ctx.params.name} name={ctx.params.name} csrf={l.csrf} t={l.t} />) },
    { path: '/sessions', render: legacy((l, ctx) => <SessionsView key={l.session.language + search(ctx)} query={search(ctx)} t={l.t} />) },
    { path: '/sessions/:id', render: legacy((l, ctx) => <SessionDetailView key={l.session.language + ctx.params.id} id={ctx.params.id} csrf={l.csrf} t={l.t} />) },
  ],
  palette: [{
    id: 'machines',
    scope: 'status:read|machines:ssh',
    search: async (q, { t }) => (await jumpThings())
      .filter(it => it.kind === 'machine' && (it.name.toLowerCase().includes(q) || (it.sub ?? '').toLowerCase().includes(q)))
      .map(it => ({ id: it.href, label: it.name, sub: it.sub, group: t('Machines'), icon: 'server', href: it.href })),
  }],
}
