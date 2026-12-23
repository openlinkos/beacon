// Machines: the bastion. The machines people and agents reach, by group, with the terminals open on them and
// their file manager; who may reach what (access rules); the sessions, live and recorded; every command and file transfer; the job centre (a command or a file on many machines,
// saved jobs and their runs); the Kubernetes clusters Beacon keeps the credentials of, each with pages of its own to
// work in it; and the databases it keeps the logins of (PostgreSQL, MySQL, SQL Server, MongoDB, Redis). Every page reads and
// writes through the REST API.
import { api } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import { can } from '../../lib/session'
import { ClustersPage } from './clusters'
import { DatabasesPage } from './databases'
import { MachinesPage } from './machines'
import { AccessRulesPage } from './rules'
import { SSHAccessPage, sshSettings } from './ssh-access'
import { JobRunsPage } from './job-runs'
import { QuickCommandPage, SendFilePage } from './quick-command'
import { CommandRecordsPage, TransfersPage } from './records'
import { SavedJobsPage } from './saved-jobs'
import { SessionsPage } from './sessions'
import { openTerminal, useTerminals } from '../../lib/stage'
import { tellingNotes } from './tree'
import { enc } from './types'
import type { Cluster, Database, MachineList, Session } from './types'

const read = 'status:read|machines:ssh'
const records = 'sessions:read|machines:ssh'
const kube = 'status:read|kubernetes:access|machines:write'
// a person who manages machines may pause access to them, without its settings
const sshAccess = sshSettings + '|machines:write'

// matches reports whether what was typed, in lower case, is in a thing's name, its note or a label of its.
function matches(q: string, name: string, note?: string, labels?: Record<string, string>): boolean {
  return [name, note ?? '', ...Object.entries(labels ?? {}).map(([k, v]) => k + '=' + v)].some(x => x.toLowerCase().includes(q))
}

// OpenTerminals is how many terminals are open, beside the page's name in the menu.
function OpenTerminals() {
  const n = useTerminals().open.length
  return n > 0 ? <span className="nav-count" data-tone="live">{n}</span> : null
}

export const access: Area = {
  id: 'access',
  nav: [
    { key: 'machines', label: msg('Machines'), path: '/machines', under: ['/terminal'], icon: 'server', scope: read, badge: OpenTerminals },
    { key: 'clusters', label: msg('Kubernetes clusters'), path: '/clusters', icon: 'container', scope: kube },
    { key: 'databases', label: msg('Databases'), path: '/databases', icon: 'database', scope: read },
    { key: 'quick-command', label: msg('Quick command'), path: '/quick-command', icon: 'zap', scope: 'machines:ssh' },
    { key: 'send-file', label: msg('Send a file'), path: '/send-file', icon: 'upload', scope: 'machines:ssh' },
    { key: 'saved-jobs', label: msg('Saved jobs'), path: '/job-schedules', icon: 'calendar-clock', scope: records },
    { key: 'job-runs', label: msg('Execution history'), path: '/jobs', icon: 'layers', scope: records },
    { key: 'access-rules', label: msg('Access rules'), path: '/access-rules', icon: 'shield', scope: 'status:read' },
    { key: 'ssh-access', label: msg('SSH access'), path: '/ssh-access', icon: 'terminal', scope: sshAccess, when: me => me.features.settings && me.kind !== 'agent' && (can(me, sshSettings) || me.kind === 'person') },
    { key: 'sessions', label: msg('Sessions'), path: '/sessions', icon: 'history', scope: read },
    { key: 'commands', label: msg('Command records'), path: '/commands', icon: 'scroll-text', scope: records },
    { key: 'file-transfers', label: msg('File transfers'), path: '/file-transfers', icon: 'folder', scope: records },
  ],
  routes: [
    { path: '/machines', scope: read, render: () => <MachinesPage /> },
    { path: '/machines/:name', scope: read, render: ({ params }) => <MachinesPage selected={params.name} /> },
    // a session over the page it was opened from, to which it goes back: a machine's, a database's, a run's, or a list of records
    { path: '/machines/:name/sessions/:id', scope: records, render: ({ params }) => <MachinesPage selected={params.name} session={params.id} /> },
    { path: '/terminal', scope: 'machines:ssh', render: () => <MachinesPage terminals /> },
    { path: '/clusters', scope: kube, render: () => <ClustersPage /> },
    // a cluster's page over the list, and one of its objects' over that; whoever only keeps clusters has its settings
    { path: '/clusters/:name', scope: kube, render: ({ params }) => <ClustersPage selected={params.name} /> },
    { path: '/clusters/:name/sessions/:id', scope: records, render: ({ params }) => <ClustersPage selected={params.name} session={params.id} /> },
    { path: '/clusters/:name/:kind', scope: kube, render: ({ params }) => <ClustersPage selected={params.name} kind={params.kind} /> },
    { path: '/clusters/:name/:kind/:item', scope: 'kubernetes:access', render: ({ params }) => <ClustersPage selected={params.name} kind={params.kind} object={{ name: params.item }} /> },
    { path: '/clusters/:name/:kind/:namespace/:item', scope: 'kubernetes:access', render: ({ params }) => <ClustersPage selected={params.name} kind={params.kind} object={{ namespace: params.namespace, name: params.item }} /> },
    // older links to a pod's logs, a shell in it and its files, which are tabs of its page
    ...(['logs', 'terminal', 'files'] as const).map((view): Area['routes'][number] => (
      { path: '/clusters/:name/pods/:namespace/:item/' + view, scope: 'kubernetes:access', render: ({ params }) => <ClustersPage selected={params.name} object={{ namespace: params.namespace, name: params.item }} view={view} /> }
    )),
    { path: '/databases', scope: read, render: () => <DatabasesPage /> },
    { path: '/databases/:name', scope: read, render: ({ params }) => <DatabasesPage selected={params.name} /> },
    { path: '/databases/:name/sessions/:id', scope: records, render: ({ params }) => <DatabasesPage selected={params.name} session={params.id} /> },
    { path: '/sessions', scope: read, render: () => <SessionsPage /> },
    { path: '/sessions/:id', scope: records, render: ({ params }) => <SessionsPage selected={params.id} /> },
    { path: '/sessions/:id/live', scope: records, render: ({ params }) => <SessionsPage selected={params.id} view="live" /> },
    { path: '/sessions/:id/join/:share', scope: records, render: ({ params }) => <SessionsPage selected={params.id} view="join" share={params.share} /> },
    { path: '/commands', scope: records, render: () => <CommandRecordsPage /> },
    { path: '/commands/sessions/:id', scope: records, render: ({ params }) => <CommandRecordsPage session={params.id} /> },
    { path: '/file-transfers', scope: records, render: () => <TransfersPage /> },
    { path: '/file-transfers/sessions/:id', scope: records, render: ({ params }) => <TransfersPage session={params.id} /> },
    { path: '/quick-command', scope: 'machines:ssh', render: () => <QuickCommandPage /> },
    { path: '/send-file', scope: 'machines:ssh', render: () => <SendFilePage /> },
    { path: '/jobs', scope: records, render: () => <JobRunsPage /> },
    { path: '/jobs/:id', scope: records, render: ({ params }) => <JobRunsPage selected={params.id} /> },
    { path: '/jobs/:id/sessions/:session', scope: records, render: ({ params }) => <JobRunsPage selected={params.id} session={params.session} /> },
    { path: '/job-schedules', scope: records, render: () => <SavedJobsPage /> },
    { path: '/job-schedules/:id', scope: records, render: ({ params }) => <SavedJobsPage selected={params.id} /> },
    { path: '/access-rules', scope: 'status:read', render: () => <AccessRulesPage /> },
    { path: '/ssh-access', scope: sshAccess, render: () => <SSHAccessPage /> },
  ],
  redirects: [
    { from: '/settings/ssh', to: '/ssh-access' },
    { from: '/machines/:name/terminal', to: '/terminal?machine=:name' },
    { from: '/machines/:name/history', to: '/machines/:name' },
  ],
  palette: [{
    id: 'machines',
    scope: read,
    search: async (q, { t, signal }) => {
      const { machines } = await api.get<MachineList>('/machines', { signal })
      const noteOf = tellingNotes(machines)
      return machines
        .filter(m => matches(q, m.name, m.note, m.labels))
        .slice(0, 20)
        // the machine's page first, which Enter opens; connecting is a choice of its own
        .flatMap(m => [
          { id: m.name, label: m.name, sub: noteOf(m) || m.address, group: t('Machines'), icon: 'server', href: href('/machines/' + enc(m.name)) },
          ...(m.access.length ? [{ id: m.name + ':connect', label: t('Connect to {name}', { name: m.name }), sub: noteOf(m) || m.address, group: t('Machines'), icon: 'terminal', run: () => openTerminal(m.name) }] : []),
        ])
    },
  }, {
    id: 'clusters',
    scope: kube,
    search: async (q, { t, signal, me }) => (await api.get<{ clusters: Cluster[] }>('/kubernetes/clusters', { signal })).clusters
      .filter(c => (c.use || can(me, 'machines:write')) && matches(q, c.name, c.note, c.labels))
      .slice(0, 12)
      .map(c => ({ id: c.name, label: c.name, sub: c.note || c.server, group: t('Kubernetes clusters'), icon: 'container', href: href('/clusters/' + enc(c.name)) })),
  }, {
    id: 'databases',
    scope: read,
    search: async (q, { t, signal, me }) => (await api.get<{ databases: Database[] }>('/databases', { signal })).databases
      .filter(d => (d.use || can(me, 'machines:write')) && matches(q, d.name, d.note, d.labels))
      .slice(0, 12)
      .map(d => ({ id: d.name, label: d.name, sub: d.note || d.address, group: t('Databases'), icon: 'database', href: href('/databases/' + enc(d.name)) })),
  }, {
    id: 'sessions',
    scope: read,
    minQuery: 2,
    search: async (q, { t, signal }) => (await api.get<{ sessions: Session[] }>('/sessions', { signal, query: { limit: 200 } })).sessions
      .filter(s => s.id.includes(q) || s.machine.includes(q) || s.agent.toLowerCase().includes(q) || (s.command ?? '').toLowerCase().includes(q))
      .slice(0, 10)
      .map(s => ({ id: s.id, label: s.machine + ' · ' + s.agent, sub: s.command || s.kind, group: t('Sessions'), icon: 'history', href: href('/sessions/' + enc(s.id)) })),
  }],
}
