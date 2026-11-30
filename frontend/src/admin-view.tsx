import { useEffect, useState } from 'react'
import type { Label, ListMeta, Tone } from './api'
import { mutate } from './api'
import { actorName, Empty, ListFilters, Loading, Modal, PageHeading, PagerBar, useConfirm } from './components'
import { useResource } from './resources'

type AuditData = {
  entries: {
    time: string
    actor: string
    via: string
    viaCode: string
    action: string
    actionCode: string
    target: string
    targetText?: string
    detail: string
    detailSub?: string
  }[]
  list: ListMeta
}

type ChangesData = {
  changes: {
    Time: string
    Source: string
    Kind: string
    Service: string
    Machine: string
    Summary: string
    Href: string
    PostedBy: string
  }[]
  list: ListMeta
}

type ConfigVersionRow = {
  version: number
  time: string
  who: string
  via: string
  action: string
  reverts?: number
  note?: string
  summary: string
}

type ConfigHistoryData = {
  versions: ConfigVersionRow[]
  nextBefore: number
  canRevert: boolean
}

type ConfigDiffData = {
  change: ConfigVersionRow
  items: {
    kind: string
    kindLabel: string
    key: string
    op: string
    opLabel: string
    lines: { Text: string; Tone: Tone }[]
  }[]
  canRevert: boolean
}

// ---- Audit log: one kind of thing, filtered in one row

// ---- Changes: deploys, then the monitoring configuration's versions, one section under the other

export function ChangesView({ query, csrf, t }: { query: string; csrf: string; t: Label }) {
  // An address with #versions (or an old ?view=versions) opens at the versions.
  useEffect(() => {
    if (location.hash !== '#versions') return
    const timer = window.setTimeout(() => document.getElementById('versions')?.scrollIntoView(), 300)
    return () => window.clearTimeout(timer)
  }, [])
  return (
    <div className="page-stack">
      <PageHeading title={t('changesNav')} />
      <section className="page-section" id="deploys" aria-labelledby="deploys-title">
        <div className="section-heading"><h2 id="deploys-title">{t('deploysSection')}</h2></div>
        <DeployChanges query={query} t={t} />
      </section>
      <section className="page-section" id="versions" aria-labelledby="versions-title">
        <div className="section-heading"><h2 id="versions-title">{t('configVersionsSection')}</h2></div>
        <ConfigVersions csrf={csrf} t={t} />
      </section>
    </div>
  )
}

function DeployChanges({ query, t }: { query: string; t: Label }) {
  const resource = useResource<ChangesData>('/changes' + query)
  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  const data = resource.data
  if (!data) return <Loading t={t} />
  return (
    <>
      {(data.changes.length > 0 || data.list.On > 0) && <ListFilters list={data.list} t={t} />}
      {data.changes.length ? (
        <div className="panel table-panel">
          <div className="table-scroll">
            <table className="resource-table">
              <thead>
                <tr>
                  <th scope="col">{t('time')}</th>
                  <th scope="col">{t('kind')}</th>
                  <th scope="col">{t('target')}</th>
                  <th scope="col">{t('detail')}</th>
                  <th scope="col">{t('source')}</th>
                </tr>
              </thead>
              <tbody>
                {data.changes.map((c, idx) => (
                  <tr key={idx}>
                    <td className="cell-when" data-label={t('time')}>{c.Time}</td>
                    <td className="cell-nowrap" data-label={t('kind')}><strong>{c.Kind}</strong></td>
                    <td className="cell-nowrap" data-label={t('target')}>{c.Service || c.Machine || '—'}</td>
                    <td className="cell-text cell-head">
                      {c.Href ? <a href={c.Href} target="_blank" rel="noopener">{c.Summary}</a> : c.Summary}
                    </td>
                    <td className="cell-nowrap" data-label={t('source')}>
                      <code className="mono-chip">{c.Source}</code>
                      {c.PostedBy && c.PostedBy.toLowerCase() !== c.Source.toLowerCase() && (
                        <span className="row-sub">{actorName(c.PostedBy, t)}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : <Empty icon="history">{data.list.On ? t('noMatches') : t('changesEmpty')}</Empty>}
      <PagerBar list={data.list} t={t} />
    </>
  )
}

function ConfigVersions({ csrf, t }: { csrf: string; t: Label }) {
  const [before, setBefore] = useState(0)
  const [rev, setRev] = useState(0)
  const resource = useResource<ConfigHistoryData>('/config/history' + (before ? `?before=${before}` : ''), rev)
  const [diffVersion, setDiffVersion] = useState(0)
  const diff = useResource<ConfigDiffData>(diffVersion > 0 ? `/config/history/${diffVersion}` : '/session', rev)
  const [confirm, confirmDialog] = useConfirm(t)

  const undo = (version: number) => confirm({
    title: t('confirmUndoTitle').replace('{n}', String(version)),
    consequence: t('confirmUndoText'),
    confirmLabel: t('undoChange'),
    run: async () => {
      await mutate('POST', `/config/history/${version}/revert`, csrf, { note: `Revert #${version}` })
      setDiffVersion(0)
      setBefore(0)
      setRev(n => n + 1)
    },
  })

  const data = resource.data
  return (
    <>
      {resource.error ? <Empty icon="triangle-alert">{t('loadError')}</Empty>
        : !data ? <Loading t={t} />
        : data.versions.length ? (
          <div className="panel table-panel">
            <div className="table-scroll">
              <table className="resource-table">
                <thead>
                  <tr>
                    <th scope="col">{t('version')}</th>
                    <th scope="col">{t('time')}</th>
                    <th scope="col">{t('who')}</th>
                    <th scope="col">{t('whatChanged')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.versions.map(v => (
                    <tr key={v.version}>
                      <td className="cell-nowrap cell-head">
                        <button type="button" className="link-btn row-title" title={t('viewChange')} onClick={() => setDiffVersion(v.version)}>
                          {t('versionN').replace('{n}', String(v.version))}
                        </button>
                      </td>
                      <td className="cell-when" data-label={t('time')}>{v.time}</td>
                      <td className="cell-nowrap" data-label={t('who')}>
                        <strong>{actorName(v.who, t)}</strong>
                        {v.via && !v.who.startsWith('cli:') && <span className="row-sub">{v.via}</span>}
                      </td>
                      <td className="cell-text" data-label={t('whatChanged')}>
                        <span>{v.action}{v.summary ? ` · ${v.summary}` : ''}</span>
                        {v.note && <span className="row-sub">{v.note}</span>}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : <Empty icon="layers">{t('noMatches')}</Empty>}
      {data && (before > 0 || data.nextBefore > 0) && (
        <nav className="pager">
          <span />
          <div className="pager-btns">
            {before > 0 && <button type="button" className="button btn-sm" onClick={() => setBefore(0)}>{t('newestVersions')}</button>}
            {data.nextBefore > 0 && (
              <button type="button" className="button btn-sm" onClick={() => setBefore(data.nextBefore)}>{t('olderVersions')}</button>
            )}
          </div>
        </nav>
      )}

      <Modal
        open={diffVersion > 0}
        title={t('versionChanges').replace('{n}', String(diffVersion))}
        wide
        onClose={() => setDiffVersion(0)}
      >
        {diffVersion > 0 && diff.data ? (
          <div className="ws-form">
            {diff.data.items.map((it, idx) => (
              <div key={idx} className="diff-block">
                <strong>{`${it.opLabel} · ${it.kindLabel}: ${it.key}`}</strong>
                <pre className="change-diff">
                  {it.lines.map((ln, lIdx) => (
                    <span key={lIdx} data-tone={ln.Tone || undefined}>{ln.Text}</span>
                  ))}
                </pre>
              </div>
            ))}
            <div className="modal-actions">
              {diff.data.canRevert && (
                <button type="button" className="button danger" onClick={() => undo(diffVersion)}>
                  {t('undoChange')}
                </button>
              )}
              <button type="button" className="button primary" onClick={() => setDiffVersion(0)}>{t('close')}</button>
            </div>
          </div>
        ) : <Loading t={t} />}
      </Modal>
      {confirmDialog}
    </>
  )
}
