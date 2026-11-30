// The platform: the overview, administration (people, agents, tokens, audit, settings, MCP and the
// API), one's own account, and signing in. Most pages here are the older ones until they move onto the
// REST API.
import { ChangesView, SettingsView } from '../../admin-view'
import { ApiPage, McpPage } from '../../capabilities-page'
import { Overview } from '../../overview'
import { PublicAuthPage } from '../../public-auth'
import { legacy, search } from '../../legacy'
import { api } from '../../lib/api'
import { href } from '../../lib/router'
import { AccountPage } from './account'
import { AgentsPage } from './agents'
import { GroupsPage } from './groups'
import { AuditPage, SignInsPage } from './logs'
import { PeoplePage } from './people'
import { SettingsPage } from './settings'
import { SignInPage } from './signin'
import { TokensPage } from './tokens'
import { msg } from '../../lib/i18n'
import type { Area, RouteDef } from '../../lib/router'

// The sign-in, setup, invitation and reset pages read their words with the page they show; these
// stand in until it has come.
const publicFallbackLabels: Record<string, string> = {
  failed: 'Request failed',
  loadError: 'Failed to load data',
  loading: 'Loading...',
  backHome: 'Beacon home',
  signInHeadline: 'Operations infrastructure for people and AI agents',
  signInTagline: 'Monitoring from many locations, an SSH channel, credential custody and a full audit log.',
  highlightProbe: 'Multi-location probing',
  highlightSSH: '5-min SSH certificates',
  highlightMCP: 'Native MCP + OAuth 2.1',
}

const publicAuth = (route: string): RouteDef => ({
  path: '/' + route,
  public: true,
  render: ctx => (
    <PublicAuthPage key={route + search(ctx)} route={route} search={search(ctx)} t={key => publicFallbackLabels[key] ?? key} />
  ),
})

export const platform: Area = {
  id: 'platform',
  nav: [
    { group: 'top', items: [{ key: 'overview', label: msg('Overview'), path: '/', icon: 'layout-dashboard' }] },
    {
      group: 'audit',
      items: [
        { key: 'sign-ins', label: msg('Sign-ins'), path: '/sign-ins', icon: 'log-in', when: me => me.kind === 'person' || me.admin, order: 4 },
        { key: 'audit', label: msg('Audit log'), path: '/audit', icon: 'file-text', scope: 'status:read', order: 5 },
        { key: 'changes', label: msg('Changes'), path: '/changes', icon: 'git-commit', scope: 'status:read', order: 6 },
      ],
    },
    {
      group: 'administration',
      items: [
        { key: 'people', label: msg('People'), path: '/people', icon: 'users', scope: 'accounts:write', when: me => me.kind !== 'agent' },
        { key: 'groups', label: msg('Groups'), path: '/groups', icon: 'group', scope: 'status:read' },
        { key: 'agents', label: msg('Agents'), path: '/agents', icon: 'bot' },
        { key: 'tokens', label: msg('Tokens'), path: '/tokens', icon: 'key-round' },
        {
          key: 'settings', label: msg('Settings'), path: '/settings', icon: 'settings', scope: 'config:write|accounts:write',
          when: me => me.features.settings && me.kind !== 'agent',
        },
        { key: 'mcp', label: msg('MCP'), path: '/mcp', icon: 'plug' },
        { key: 'api', label: msg('API'), path: '/api', icon: 'braces' },
      ],
    },
  ],
  routes: [
    { path: '/sign-in', public: true, render: ctx => <SignInPage next={ctx.query.get('next')} /> },
    publicAuth('setup'),
    publicAuth('join'),
    publicAuth('reset'),
    { path: '/', render: legacy(l => <Overview key={l.session.language} t={l.t} />) },
    { path: '/people', scope: 'accounts:write', render: () => <PeoplePage /> },
    { path: '/people/:name', scope: 'accounts:write', render: ({ params }) => <PeoplePage selected={params.name} /> },
    { path: '/groups', scope: 'status:read', render: () => <GroupsPage /> },
    { path: '/groups/:name', scope: 'status:read', render: ({ params }) => <GroupsPage selected={params.name} /> },
    { path: '/agents', render: () => <AgentsPage /> },
    { path: '/agents/:name', render: ({ params }) => <AgentsPage selected={params.name} /> },
    { path: '/tokens', render: () => <TokensPage /> },
    { path: '/account', render: () => <AccountPage /> },
    { path: '/audit', scope: 'status:read', render: () => <AuditPage /> },
    { path: '/sign-ins', render: () => <SignInsPage /> },
    { path: '/changes', render: legacy((l, ctx) => <ChangesView key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    {
      path: '/settings/:section',
      render: legacy((l, ctx) => (
        <SettingsPage
          section={ctx.params.section}
          legacy={<SettingsView key={l.session.language} query={search(ctx)} csrf={l.csrf} onSessionChange={l.reload} t={l.t} />}
        />
      )),
    },
    { path: '/mcp', render: legacy(l => <McpPage key={l.session.language} session={l.session} t={l.t} />) },
    { path: '/api', render: legacy(l => <ApiPage key={l.session.language} session={l.session} t={l.t} />) },
  ],
  redirects: [
    { from: '/settings', to: '/settings/general' },
    { from: '/members', to: '/people' },
    { from: '/members/agents/:name', to: '/agents/:name' },
    { from: '/members/:name', to: '/people/:name' },
  ],
  palette: [{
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
