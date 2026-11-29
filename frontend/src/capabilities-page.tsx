import { useState } from 'react'
import type { CapabilitiesData, Label, WorkspaceSession } from './api'
import { CopyBlock, Empty, Loading, PageHeading } from './components'
import { Icon } from './icons'
import { Link } from './navigation'
import { useResource } from './resources'

// The two ways a program connects to Beacon, a page each: MCP (Claude Code, Codex and other clients,
// and the tools they get) and the REST API (its address, how to authenticate, and its endpoints). Both
// group what they offer by the same areas as the sidebar.

type ConnectData = CapabilitiesData & {
  summary: string
  claudeCmd: string
  codexCmd: string
  apiBase: string
}

type Operation = CapabilitiesData['domains'][number]['operations'][number]

const areaIcons: Record<string, string> = {
  incidents: 'triangle-alert',
  monitoring: 'activity',
  machines: 'server',
  status: 'globe',
  identity: 'users',
  governance: 'settings',
}

function useConnect(t: Label) {
  const resource = useResource<ConnectData>('/capabilities')
  if (resource.error) return { view: <Empty icon="triangle-alert">{t('loadError')}</Empty> }
  if (!resource.data) return { view: <Loading t={t} /> }
  return { data: resource.data }
}

function splitRest(rest: string): [string, string] {
  const space = rest.indexOf(' ')
  if (space < 0) return ['', rest]
  return [rest.slice(0, space), rest.slice(space + 1)]
}

function accessLabel(access: string, t: Label): string {
  if (access === 'destructive') return t('accessDestructive')
  if (access === 'write') return t('accessWrite')
  return ''
}

export function McpPage({ session, t }: { session: WorkspaceSession; t: Label }) {
  const { data, view } = useConnect(t)
  const [query, setQuery] = useState('')
  const [mineOnly, setMineOnly] = useState(false)
  if (!data) return view

  const mcpURL = data.features.mcp_endpoint || session.mcpEndpoint
  const q = query.trim().toLowerCase()
  const keep = (op: Operation) =>
    (!mineOnly || op.available) && (!q || op.tool.toLowerCase().includes(q) || op.summary.toLowerCase().includes(q))
  const areas = data.domains.map(d => ({ ...d, operations: d.operations.filter(keep) })).filter(d => d.operations.length > 0)

  return (
    <div className="page-stack">
      <PageHeading title={t('mcp')} />

      <section className="panel">
        <div className="panel-head">
          <h2>{t('connectClient')}</h2>
          <code className="mono-chip endpoint-pill">{mcpURL}</code>
        </div>
        <p className="field-help">{t('oauthHelp')}</p>
        <div className="connect-grid">
          <CopyBlock title="Claude Code" code={data.claudeCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <CopyBlock title="Codex" code={data.codexCmd} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <CopyBlock title={t('otherClients')} label="Streamable HTTP" code={mcpURL} copyLabel={t('copy')} copiedLabel={t('copied')} />
        </div>
        <p className="field-help">
          {t('mcpAgentsNote')} <Link href="/workspace/agents">{t('agents')}</Link>
        </p>
        <p className="field-help">{t('mcpTokenHint')}</p>
      </section>

      <section className="access-section">
        <div className="section-heading">
          <h2>{t('tools')}</h2>
        </div>
        <p className="connect-summary">{data.summary}</p>
        <div className="toolbar-row connect-filters">
          <div className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" value={query} onChange={e => setQuery(e.target.value)} placeholder={t('search')} aria-label={t('search')} />
          </div>
          <label className="toggle-pill">
            <input type="checkbox" checked={mineOnly} onChange={e => setMineOnly(e.target.checked)} />
            <span>{t('availableOnly')}</span>
          </label>
        </div>
        {areas.length ? (
          <div className="area-list">
            {areas.map(area => (
              <article className="panel area-card" key={area.id}>
                <h3 className="area-title">
                  <Icon name={areaIcons[area.id] || 'layers'} size="sm" />
                  <span>{area.title}</span>
                </h3>
                <ul className="tool-grid">
                  {area.operations.map(op => (
                    <li key={op.tool} className={op.available ? 'tool-item' : 'tool-item is-off'}>
                      <div className="tool-line">
                        <code className="tool-name">{op.tool}</code>
                        {accessLabel(op.access, t) && <span className="tool-tag" data-access={op.access}>{accessLabel(op.access, t)}</span>}
                      </div>
                      <p>{op.summary}</p>
                      {!op.available && (
                        <p className="tool-off">
                          <Icon name="lock" size="xs" />
                          <span>{op.unavailable_reason || t('notForYou')}</span>
                        </p>
                      )}
                    </li>
                  ))}
                </ul>
              </article>
            ))}
          </div>
        ) : <Empty icon="search">{t('noMatches')}</Empty>}
      </section>

      {data.prompts.length > 0 && (
        <section className="access-section">
          <div className="section-heading">
            <h2>{t('prompts')}</h2>
          </div>
          <ul className="tool-grid panel">
            {data.prompts.map(p => (
              <li key={p.name} className="tool-item">
                <div className="tool-line">
                  <code className="tool-name">{p.name}</code>
                  <span>{p.title}</span>
                </div>
                <p>{p.description}</p>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  )
}

export function ApiPage({ session, t }: { session: WorkspaceSession; t: Label }) {
  const { data, view } = useConnect(t)
  if (!data) return view
  const openApiURL = data.features.openapi_url || session.openApiHref

  return (
    <div className="page-stack">
      <PageHeading
        title={t('api')}
        actions={
          <a className="button" href={openApiURL} target="_blank" rel="noopener">
            <Icon name="external-link" size="xs" />
            <span>{t('openApiSpec')}</span>
          </a>
        }
      />

      <section className="panel">
        <div className="connect-grid">
          <CopyBlock title={t('baseUrl')} code={data.apiBase} copyLabel={t('copy')} copiedLabel={t('copied')} />
          <CopyBlock title={t('example')} code={`curl -H "Authorization: Bearer $BEACON_TOKEN" ${data.apiBase}/token`} copyLabel={t('copy')} copiedLabel={t('copied')} />
        </div>
        <p className="field-help">
          {t('apiAuthHint')} <Link href="/workspace/agents">{t('agents')}</Link>
          <span aria-hidden="true"> · </span>
          <Link href="/workspace/tokens">{t('tokens')}</Link>
        </p>
        <p className="field-help">{t('apiErrorsHint')}</p>
      </section>

      <section className="access-section">
        <div className="section-heading">
          <h2>{t('endpoints')}</h2>
        </div>
        <div className="area-list">
          {data.domains.map(area => (
            <article className="panel table-panel area-card" key={area.id}>
              <div className="panel-head">
                <h3 className="area-title">
                  <Icon name={areaIcons[area.id] || 'layers'} size="sm" />
                  <span>{area.title}</span>
                </h3>
              </div>
              <div className="table-scroll">
                <table className="resource-table endpoint-table">
                  <tbody>
                    {area.operations.map(op => {
                      const [method, path] = splitRest(op.rest)
                      return (
                        <tr key={op.tool}>
                          <td className="endpoint-cell">
                            <span className="http-method" data-method={method}>{method}</span>
                            <code>{path}</code>
                          </td>
                          <td>{op.summary}</td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            </article>
          ))}
        </div>
      </section>
    </div>
  )
}
