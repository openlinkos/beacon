// The platform: administration (people, groups, agents, tokens, settings, MCP and the API), the audit
// pages, one's own account, signing in and the pages one-time links open, all on the REST API.
import { api } from '../../lib/api'
import { href } from '../../lib/router'
import { AccessRequestsPage } from './access-requests'
import { AccountPage } from './account'
import { ConnectedExtensionPage, ConnectExtensionPage } from './extension'
import { AgentsPage } from './agents'
import { ChangesPage } from './changes'
import { ApiPage, McpPage } from './connect'
import { GroupsPage } from './groups'
import { InputDialog } from './inputs'
import { LinkPage } from './links'
import { AuditPage, SignInsPage } from './logs'
import { PeoplePage } from './people'
import { SettingsPage, systemSettings } from './settings'
import { functionSettings, settingsFor } from './settings-search'
import { SignInPage } from './signin'
import { TimelinePage } from './timeline'
import { TokensPage } from './tokens'
import { msg } from '../../lib/i18n'
import type { Area } from '../../lib/router'

// Whoever holds one of these reads the timeline, each what the records' own pages show them.
const timelineScope = 'status:read|sessions:read|machines:ssh|kubernetes:access'

export const platform: Area = {
  id: 'platform',
  nav: [
    { key: 'sign-ins', label: msg('Sign-ins'), path: '/sign-ins', icon: 'log-in', when: me => me.kind === 'person' || me.admin },
    { key: 'audit', label: msg('Audit log'), path: '/audit', icon: 'file-text', scope: 'status:read' },
    { key: 'changes', label: msg('Changes'), path: '/changes', icon: 'git-commit', scope: 'status:read' },
    { key: 'people', label: msg('People'), path: '/people', icon: 'users', scope: 'accounts:write', when: me => me.kind !== 'agent' },
    { key: 'groups', label: msg('Groups'), path: '/groups', icon: 'group', scope: 'status:read' },
    { key: 'agents', label: msg('Agents'), path: '/agents', under: ['/inputs'], icon: 'bot' },
    { key: 'tokens', label: msg('Tokens'), path: '/tokens', icon: 'key-round' },
    { key: 'access-requests', label: msg('Access requests'), path: '/access-requests', icon: 'shield' },
    { key: 'settings-general', label: msg('General'), path: '/settings/general', icon: 'settings', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
    { key: 'settings-security', label: msg('Security'), path: '/settings/security', icon: 'shield', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
    { key: 'settings-storage', label: msg('Storage'), path: '/settings/storage', icon: 'database', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
    { key: 'settings-email', label: msg('Email'), path: '/settings/email', icon: 'mail', scope: 'config:write|accounts:write', when: me => me.features.settings && me.kind !== 'agent' },
    { key: 'account', label: msg('My account'), path: '/account', icon: 'user', when: me => me.kind === 'person' },
    { key: 'mcp', label: msg('MCP'), path: '/mcp', icon: 'plug' },
    { key: 'api', label: msg('API'), path: '/api', icon: 'braces' },
  ],
  unlisted: [{ key: 'timeline', label: msg('Timeline'), path: '/timeline', icon: 'calendar-clock', scope: timelineScope }],
  routes: [
    { path: '/sign-in', public: true, render: ctx => <SignInPage next={ctx.query.get('next')} /> },
    { path: '/setup', public: true, render: ctx => <LinkPage route="setup" code={ctx.query.get('code') ?? ''} /> },
    { path: '/join', public: true, render: ctx => <LinkPage route="join" code={ctx.query.get('code') ?? ''} /> },
    { path: '/reset', public: true, render: ctx => <LinkPage route="reset" code={ctx.query.get('code') ?? ''} /> },
    { path: '/verify', public: true, render: ctx => <LinkPage route="verify" code={ctx.query.get('code') ?? ''} /> },
    { path: '/people', scope: 'accounts:write', render: () => <PeoplePage /> },
    { path: '/people/:name', scope: 'accounts:write', render: ({ params }) => <PeoplePage selected={params.name} /> },
    { path: '/groups', scope: 'status:read', render: () => <GroupsPage /> },
    { path: '/groups/:name', scope: 'status:read', render: ({ params }) => <GroupsPage selected={params.name} /> },
    { path: '/agents', render: () => <AgentsPage /> },
    { path: '/agents/:name', render: ({ params }) => <AgentsPage selected={params.name} /> },
    { path: '/inputs/:id', render: ({ params }) => <><AgentsPage /><InputDialog key={params.id} id={params.id} /></> },
    { path: '/access-requests', render: () => <AccessRequestsPage /> },
    { path: '/access-requests/:id', render: ({ params }) => <AccessRequestsPage selected={params.id} /> },
    { path: '/tokens', render: () => <TokensPage /> },
    { path: '/tokens/:name', render: ({ params }) => <TokensPage selected={params.name} /> },
    { path: '/account', render: () => <AccountPage /> },
    { path: '/connect-extension', shell: false, render: ctx => <ConnectExtensionPage query={ctx.query} /> },
    { path: '/connect-extension/done', public: true, render: ctx => <ConnectedExtensionPage hash={ctx.hash} /> },
    { path: '/audit', scope: 'status:read', render: () => <AuditPage /> },
    { path: '/audit/:seq', scope: 'status:read', render: ({ params }) => <AuditPage selected={params.seq} /> },
    { path: '/timeline', scope: timelineScope, render: () => <TimelinePage /> },
    { path: '/sign-ins', render: () => <SignInsPage /> },
    { path: '/sign-ins/:seq', render: ({ params }) => <SignInsPage selected={params.seq} /> },
    { path: '/changes', scope: 'status:read', render: () => <ChangesPage /> },
    { path: '/settings/general', scope: 'config:write|accounts:write', render: () => <SettingsPage section="general" /> },
    { path: '/settings/security', scope: 'config:write|accounts:write', render: () => <SettingsPage section="security" /> },
    { path: '/settings/email', scope: 'config:write|accounts:write', render: () => <SettingsPage section="email" /> },
    { path: '/settings/storage', scope: 'config:write|accounts:write', render: () => <SettingsPage section="storage" /> },
    { path: '/mcp', render: () => <McpPage /> },
    { path: '/api', render: () => <ApiPage /> },
  ],
  palette: [{
    id: 'settings',
    scope: 'config:write|accounts:write',
    minQuery: 2,
    search: (q, { t, me }) => !me.features.settings || me.kind === 'agent' ? [] : settingsFor(q, [...systemSettings(), ...functionSettings], t)
      .filter(s => !s.path.startsWith('/vault/') || me.role === 'owner')
      .map(s => ({
        id: s.path + s.group + s.label, label: t(s.label), sub: t(s.page) + (s.group === s.label ? '' : ' › ' + t(s.group)), group: t('Settings'), icon: 'settings',
        href: href(s.path) + (s.field ? '#set-' + s.field : ''),
      })),
  }, {
    id: 'groups',
    scope: 'status:read',
    search: async (q, { t, signal }) => (await api.get<{ groups: { name: string; description?: string }[] }>('/groups', { signal })).groups
      .filter(g => g.name.includes(q) || (g.description ?? '').toLowerCase().includes(q))
      .map(g => ({ id: g.name, label: g.name, sub: g.description, group: t('Groups'), icon: 'group', href: href('/groups/' + encodeURIComponent(g.name)) })),
  }, {
    id: 'people',
    scope: 'accounts:write',
    search: async (q, { t, signal }) => (await api.get<{ users: { username: string; display_name: string }[] }>('/users', { signal })).users
      .filter(p => p.username.includes(q) || p.display_name.toLowerCase().includes(q))
      .map(p => ({ id: p.username, label: p.display_name || p.username, sub: p.username, group: t('People'), icon: 'user', href: href('/people/' + encodeURIComponent(p.username)) })),
  }, {
    id: 'agents',
    search: async (q, { t, signal }) => (await api.get<{ agents: { name: string; owner: string }[] }>('/agents', { signal }).catch(() => ({ agents: [] }))).agents
      .filter(a => a.name.includes(q) || a.owner.includes(q))
      .map(a => ({ id: a.name, label: a.name, sub: a.owner, group: t('Agents'), icon: 'bot', href: href('/agents/' + encodeURIComponent(a.name)) })),
  }],
}
