// The platform: the overview, administration (people, agents, tokens, audit, settings, MCP and the
// API), one's own account, and signing in. Most pages here are the older ones until they move onto the
// REST API.
import { AuditView, ChangesView, SettingsView } from '../../admin-view'
import { ApiPage, McpPage } from '../../capabilities-page'
import { AccountView, AgentDetailView, AgentsView, PeopleView, PersonView, TokensView } from '../../identity-view'
import { Overview } from '../../overview'
import { PublicAuthPage } from '../../public-auth'
import { jumpThings, legacy, search } from '../../legacy'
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
      group: 'administration',
      items: [
        { key: 'people', label: msg('People'), path: '/people', icon: 'users' },
        { key: 'agents', label: msg('Agents'), path: '/agents', icon: 'bot' },
        { key: 'tokens', label: msg('Tokens'), path: '/tokens', icon: 'key-round' },
        { key: 'audit', label: msg('Audit log'), path: '/audit', icon: 'scroll-text', scope: 'status:read' },
        // Until configuration history and change events find their places.
        { key: 'changes', label: msg('Changes'), path: '/changes', icon: 'git-commit', scope: 'status:read' },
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
    publicAuth('sign-in'),
    publicAuth('setup'),
    publicAuth('join'),
    publicAuth('reset'),
    { path: '/', render: legacy(l => <Overview key={l.session.language} t={l.t} />) },
    { path: '/people', render: legacy(l => <PeopleView key={l.session.language} csrf={l.csrf} t={l.t} />) },
    { path: '/people/:name', render: legacy((l, ctx) => <PersonView key={l.session.language + ctx.params.name} username={ctx.params.name} csrf={l.csrf} t={l.t} />) },
    { path: '/agents', render: legacy((l, ctx) => <AgentsView key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    { path: '/agents/:name', render: legacy((l, ctx) => <AgentDetailView key={l.session.language + ctx.params.name} name={ctx.params.name} csrf={l.csrf} t={l.t} />) },
    { path: '/tokens', render: legacy(l => <TokensView key={l.session.language} csrf={l.csrf} t={l.t} />) },
    { path: '/account', render: legacy(l => <AccountView key={l.session.language} csrf={l.csrf} onSessionChange={l.reload} t={l.t} />) },
    { path: '/audit', render: legacy((l, ctx) => <AuditView key={l.session.language + search(ctx)} query={search(ctx)} t={l.t} />) },
    { path: '/changes', render: legacy((l, ctx) => <ChangesView key={l.session.language + search(ctx)} query={search(ctx)} csrf={l.csrf} t={l.t} />) },
    {
      path: '/settings',
      render: legacy((l, ctx) => <SettingsView key={l.session.language} query={search(ctx)} csrf={l.csrf} onSessionChange={l.reload} t={l.t} />),
    },
    { path: '/mcp', render: legacy(l => <McpPage key={l.session.language} session={l.session} t={l.t} />) },
    { path: '/api', render: legacy(l => <ApiPage key={l.session.language} session={l.session} t={l.t} />) },
  ],
  redirects: [
    { from: '/members', to: '/people' },
    { from: '/members/agents/:name', to: '/agents/:name' },
    { from: '/members/:name', to: '/people/:name' },
  ],
  palette: [{
    id: 'agents',
    search: async (q, { t }) => (await jumpThings())
      .filter(it => it.kind === 'agent' && it.name.toLowerCase().includes(q))
      .map(it => ({ id: it.href, label: it.name, group: t('Agents'), icon: 'bot', href: it.href })),
  }],
}
