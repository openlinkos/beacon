// Machines: the bastion. The machines people and agents reach, by group; who may reach what (access
// rules); account templates, a machine account added to many machines at once; the browser terminal with its file manager; the sessions, live and recorded; every command and file transfer; and jobs on several
// machines; the Kubernetes clusters Beacon keeps the credentials of, each with pages of its own to
// work in it; and the databases it keeps the logins of (PostgreSQL, MySQL, SQL Server, MongoDB, Redis). Every page reads and
// writes through the REST API.
import { api } from '../../lib/api'
import { msg } from '../../lib/i18n'
import { href } from '../../lib/router'
import type { Area } from '../../lib/router'
import { ClusterPage, ObjectPage, PodFilesPage, PodLogsPage, PodTerminalPage } from './cluster'
import { ClustersPage } from './clusters'
import { DatabasesPage } from './databases'
import { MachinesPage } from './machines'
import { AccessRulesPage } from './rules'
import { CommandRecordsPage, JobsPage, TransfersPage } from './records'
import { SchedulesPage } from './schedules'
import { LiveSessionPage, SessionPage, SessionsPage } from './sessions'
import { JoinSessionPage } from './share'
import { AccountTemplatesPage } from './templates'
import { TerminalWorkspace } from './terminal'
import { enc } from './types'
import type { MachineList, Session } from './types'

const read = 'status:read|machines:ssh'
const records = 'sessions:read|machines:ssh'
const kube = 'status:read|kubernetes:access|machines:write'

export const access: Area = {
  id: 'access',
  nav: [{
    group: 'machines',
    items: [
      { key: 'machines', label: msg('Machines'), path: '/machines', icon: 'server', scope: read },
      { key: 'terminal', label: msg('Terminal'), path: '/terminal', icon: 'terminal', scope: 'machines:ssh', when: me => me.kind === 'person' },
      { key: 'clusters', label: msg('Kubernetes clusters'), path: '/clusters', icon: 'container', scope: kube },
      { key: 'databases', label: msg('Databases'), path: '/databases', icon: 'database', scope: read },
      { key: 'jobs', label: msg('Jobs'), path: '/jobs', icon: 'layers', scope: records },
      { key: 'access-rules', label: msg('Access rules'), path: '/access-rules', icon: 'shield', scope: 'status:read' },
      { key: 'account-templates', label: msg('Account templates'), path: '/account-templates', icon: 'user', scope: read },
    ],
  }, {
    // What was done on the machines, beside the other records, as JumpServer keeps its audits.
    group: 'audit',
    items: [
      { key: 'sessions', label: msg('Sessions'), path: '/sessions', icon: 'history', scope: read, order: 1 },
      { key: 'commands', label: msg('Command records'), path: '/commands', icon: 'scroll-text', scope: records, order: 2 },
      { key: 'file-transfers', label: msg('File transfers'), path: '/file-transfers', icon: 'folder', scope: records, order: 3 },
    ],
  }],
  routes: [
    { path: '/machines', scope: read, render: () => <MachinesPage /> },
    { path: '/machines/:name', scope: read, render: ({ params }) => <MachinesPage selected={params.name} /> },
    { path: '/terminal', scope: 'machines:ssh', render: () => <TerminalWorkspace /> },
    { path: '/clusters', scope: kube, render: () => <ClustersPage /> },
    // a cluster's own pages: its objects by kind, an object, a pod's logs and a shell in a pod
    { path: '/clusters/:name', scope: 'kubernetes:access', render: ({ params }) => <ClusterPage key={params.name} cluster={params.name} kind="pods" /> },
    { path: '/clusters/:name/:kind', scope: 'kubernetes:access', render: ({ params }) => <ClusterPage key={params.name + '/' + params.kind} cluster={params.name} kind={params.kind} /> },
    { path: '/clusters/:name/:kind/:item', scope: 'kubernetes:access', render: ({ params }) => <ObjectPage cluster={params.name} kind={params.kind} name={params.item} /> },
    { path: '/clusters/:name/:kind/:namespace/:item', scope: 'kubernetes:access', render: ({ params }) => <ObjectPage cluster={params.name} kind={params.kind} namespace={params.namespace} name={params.item} /> },
    { path: '/clusters/:name/pods/:namespace/:item/logs', scope: 'kubernetes:access', render: ({ params }) => <PodLogsPage cluster={params.name} namespace={params.namespace} pod={params.item} /> },
    { path: '/clusters/:name/pods/:namespace/:item/terminal', scope: 'kubernetes:access', render: ({ params }) => <PodTerminalPage key={[params.name, params.namespace, params.item].join('/')} cluster={params.name} namespace={params.namespace} pod={params.item} /> },
    { path: '/clusters/:name/pods/:namespace/:item/files', scope: 'kubernetes:access', render: ({ params }) => <PodFilesPage cluster={params.name} namespace={params.namespace} pod={params.item} /> },
    { path: '/databases', scope: read, render: () => <DatabasesPage /> },
    { path: '/sessions', scope: read, render: () => <SessionsPage /> },
    { path: '/sessions/:id', scope: records, render: ({ params }) => <SessionPage key={params.id} id={params.id} /> },
    { path: '/sessions/:id/live', scope: records, render: ({ params }) => <LiveSessionPage key={params.id} id={params.id} /> },
    { path: '/sessions/:id/join/:share', scope: records, render: ({ params }) => <JoinSessionPage key={params.id + '/' + params.share} id={params.id} share={params.share} /> },
    { path: '/commands', scope: records, render: () => <CommandRecordsPage /> },
    { path: '/file-transfers', scope: records, render: () => <TransfersPage /> },
    { path: '/jobs', scope: records, render: () => <JobsPage /> },
    { path: '/jobs/:id', scope: records, render: ({ params }) => <JobsPage selected={params.id} /> },
    { path: '/job-schedules', scope: records, render: () => <SchedulesPage /> },
    { path: '/access-rules', scope: 'status:read', render: () => <AccessRulesPage /> },
    { path: '/account-templates', scope: read, render: () => <AccountTemplatesPage /> },
  ],
  redirects: [
    { from: '/machines/:name/terminal', to: '/terminal?machine=:name' },
    { from: '/machines/:name/history', to: '/machines/:name' },
  ],
  palette: [{
    id: 'machines',
    scope: read,
    search: async (q, { t, signal }) => (await api.get<MachineList>('/machines', { signal })).machines
      .filter(m => m.name.includes(q) || (m.note ?? '').toLowerCase().includes(q) || Object.entries(m.labels).some(([k, v]) => (k + '=' + v).includes(q)))
      .slice(0, 20)
      .map(m => ({ id: m.name, label: m.name, sub: m.note || m.address, group: t('Machines'), icon: 'server', href: href('/machines/' + enc(m.name)) })),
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
