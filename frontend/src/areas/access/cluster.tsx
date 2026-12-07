// A Kubernetes cluster in the console, the way Headlamp, Lens or the Kubernetes Dashboard show one: its
// objects by kind (/clusters/NAME/KIND, filtered by namespace and searched by name), an object's page
// with its YAML (/clusters/NAME/KIND/NAMESPACE/OBJECT) to edit and apply, delete, scale and restart, a
// pod's logs (…/logs), a shell in a pod (…/terminal) and its files (…/files: through the REST API's file manager,
// which runs its commands in the container through the same proxy). The list of clusters stays on its own page
// (clusters.tsx).
//
// Every request goes through Beacon's Kubernetes proxy as the person signed in (kube.ts): the access
// rules decide whether they may use the cluster, the credential Beacon keeps reaches it, and each request
// is on the record as kubectl's are, each shell a recorded session. The cluster's own RBAC decides the
// rest. Lists are read as kubectl get reads them (the API server's table), so a Secret's list carries no
// values; an object's page shows what the API answers, as kubectl get -o yaml does. Edits are JSON,
// which the API takes as it is and the record keeps with the request.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { DragEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { defaultFontSize, useTerminalPrefs } from '../../lib/terminal-prefs'
import { copyText, DataTable, EmptyState, PageHeader, Terminal, Tree, toast, useAsk, useConfirm } from '../../ui'
import type { Column, TerminalEvent, TreeNode } from '../../ui'
import { containersOf, forReading, kindGroups, kindOf, kinds, kubeFetch, kubeJSON, listPath, objectPath, pagePath, stateOf, TableAccept, toYAML } from './kube'
import type { Kind, KubeObject, Table, TableRow } from './kube'
import { join, putFile, size } from './terminal'
import { enc } from './types'
import type { Cluster, FileEntry, Session } from './types'

const kubePath = (cluster: string, rest = '') => '/clusters/' + enc(cluster) + rest

// columnWords are the API server's column names the console says in the person's language.
const columnWords: Record<string, string> = {
  'Name': msg('Name'), 'Namespace': msg('Namespace'), 'Ready': msg('Ready'), 'Status': msg('Status'), 'Restarts': msg('Restarts'),
  'Age': msg('Age'), 'Node': msg('Node'), 'Type': msg('Type'), 'Data': msg('Data'), 'Reason': msg('Reason'), 'Message': msg('Message'),
  'Object': msg('Object'), 'Last Seen': msg('Last seen'), 'Roles': msg('Roles'), 'Version': msg('Version'), 'Up-to-date': msg('Up to date'),
  'Available': msg('Available'), 'Schedule': msg('Schedule'), 'Suspend': msg('Suspended'), 'Active': msg('Active'),
  'Completions': msg('Completions'), 'Duration': msg('Duration'), 'Ports': msg('Ports'), 'Port(s)': msg('Ports'),
  'Hosts': msg('Hosts'), 'Address': msg('Address'), 'Class': msg('Class'),
}

const cellText = (v: unknown): string => (v === null || v === undefined ? '' : typeof v === 'string' ? v : typeof v === 'number' || typeof v === 'boolean' ? String(v) : JSON.stringify(v))

// tone is how a status reads at a glance: running and ready well, waiting and warnings so-so, failures badly.
function tone(text: string): string {
  if (/^(Running|Ready|Active|Bound|Complete|Completed|Succeeded|True|Normal)$/.test(text)) return text === 'Completed' || text === 'Succeeded' ? 'neutral' : 'success'
  if (/(Error|BackOff|Failed|NotReady|Evicted|OOMKilled|Unknown|Lost|Invalid)/.test(text)) return 'danger'
  if (/(Pending|Creating|Terminating|Init|Warning|SchedulingDisabled|Waiting)/.test(text)) return 'warning'
  return 'neutral'
}

// ---- the frame: where one is, and the kinds of object

function useClusterView(cluster: string) {
  return useResource<Cluster>('/kubernetes/clusters/' + enc(cluster))
}

function Crumbs({ cluster, trail }: { cluster: string; trail?: { label: string; to?: string }[] }) {
  const { t } = useI18n()
  return (
    <nav className="kube-crumbs" aria-label={t('Where you are')}>
      <a href={href('/clusters')}>{t('Kubernetes clusters')}</a>
      <span aria-hidden="true">/</span>
      <a href={href(kubePath(cluster))}><Icon name="container" size="xs" /> {cluster}</a>
      {(trail ?? []).map((c, i) => (
        <span key={i} className="kube-crumb">
          <span aria-hidden="true">/</span>
          {c.to ? <a href={href(c.to)}>{c.label}</a> : <span>{c.label}</span>}
        </span>
      ))}
    </nav>
  )
}

// Usable shows children once the cluster is known to be one the person may use; otherwise why not.
function Usable({ view, children }: { view: ReturnType<typeof useClusterView>; children: ReactNode }) {
  const { t } = useI18n()
  if (view.error) return <p className="operation-error" role="alert">{errorText(view.error)}</p>
  if (!view.data) return null
  if (!view.data.use) {
    return <EmptyState icon="shield" title={t('You may not use this cluster')}>{t('An access rule that selects the cluster gives it to you, with the kubernetes:access scope.')}</EmptyState>
  }
  return <>{children}</>
}

function ClusterFrame({ cluster, kind, trail, children }: { cluster: string; kind?: string; trail?: { label: string; to?: string }[]; children: ReactNode }) {
  const { t } = useI18n()
  const namespace = useQueryParam('namespace')
  const view = useClusterView(cluster)
  const go = (id: string) => {
    const k = kindOf(id)
    if (k) navigate(href(kubePath(cluster, '/' + k.id)) + (k.namespaced && namespace ? '?namespace=' + encodeURIComponent(namespace) : ''))
  }
  const nodes: TreeNode[] = kindGroups.map(g => ({
    id: 'group:' + g.id, label: t(g.label),
    children: kinds.filter(k => k.group === g.id).map(k => ({ id: k.id, label: t(k.label), icon: k.icon })),
  }))
  return (
    <div className="page-stack">
      <Crumbs cluster={cluster} trail={trail} />
      {view.data?.note && <p className="muted-text">{view.data.note}</p>}
      <div className="tree-table">
        <aside className="tree-pane" aria-label={t('Kinds of object')}>
          <label className="tree-select">
            <span className="sr-only">{t('Kinds of object')}</span>
            <select value={kind ?? ''} onChange={e => go(e.target.value)}>
              {kindGroups.map(g => (
                <optgroup key={g.id} label={t(g.label)}>
                  {kinds.filter(k => k.group === g.id).map(k => <option key={k.id} value={k.id}>{t(k.label)}</option>)}
                </optgroup>
              ))}
            </select>
          </label>
          <Tree nodes={nodes} selected={kind} label={t('Kinds of object')} searchable={false} onSelect={go} defaultExpanded={kindGroups.map(g => 'group:' + g.id)} />
        </aside>
        <div className="table-pane">
          <Usable view={view}>{children}</Usable>
        </div>
      </div>
    </div>
  )
}

// ---- a kind's objects

// useNamespaces lists the cluster's namespaces, for choosing one; none when the cluster does not let the
// person list them (they may still type one).
function useNamespaces(cluster: string): string[] | null {
  const [names, setNames] = useState<string[] | null>(null)
  useEffect(() => {
    const c = new AbortController()
    kubeJSON<{ items?: KubeObject[] }>(cluster, 'GET', '/api/v1/namespaces', { signal: c.signal })
      .then(l => setNames((l.items ?? []).map(n => n.metadata.name).sort()), () => { if (!c.signal.aborted) setNames(null) })
    return () => c.abort()
  }, [cluster])
  return names
}

function NamespacePicker({ cluster }: { cluster: string }) {
  const { t } = useI18n()
  const namespace = useQueryParam('namespace')
  const names = useNamespaces(cluster)
  const [typed, setTyped] = useState(namespace)
  if (names === null) {
    return (
      <form className="kube-namespace" onSubmit={e => { e.preventDefault(); setQuery({ namespace: typed.trim(), page: null }) }}>
        <input className="filter-input" value={typed} placeholder={t('All namespaces')} aria-label={t('Namespace')} spellCheck={false} onChange={e => setTyped(e.target.value)} />
      </form>
    )
  }
  return (
    <select className="kube-namespace" value={namespace} aria-label={t('Namespace')} onChange={e => setQuery({ namespace: e.target.value, page: null })}>
      <option value="">{t('All namespaces')}</option>
      {names.map(n => <option key={n} value={n}>{n}</option>)}
      {namespace && !names.includes(namespace) && <option value={namespace}>{namespace}</option>}
    </select>
  )
}

export function ClusterPage({ cluster, kind: kindId }: { cluster: string; kind: string }) {
  const { t } = useI18n()
  const kind = kindOf(kindId)
  if (!kind) {
    return (
      <ClusterFrame cluster={cluster}>
        <EmptyState icon="container" title={t('Beacon\'s console does not show this kind of object')}>{t('kubectl through Beacon reaches every kind the cluster has.')}</EmptyState>
      </ClusterFrame>
    )
  }
  return (
    <ClusterFrame cluster={cluster} kind={kind.id} trail={[{ label: t(kind.label) }]}>
      <ObjectList key={cluster + '/' + kind.id} cluster={cluster} kind={kind} />
    </ClusterFrame>
  )
}

type Listed = { rows: TableRow[]; table: Table; next?: string }

function ObjectList({ cluster, kind }: { cluster: string; kind: Kind }) {
  const { t } = useI18n()
  const chosen = useQueryParam('namespace')
  const namespace = kind.namespaced ? chosen : ''
  const [listed, setListed] = useState<Listed | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [round, setRound] = useState(0)
  const controller = useRef<AbortController | null>(null)

  async function load(more?: string) {
    controller.current?.abort()
    const c = new AbortController()
    controller.current = c
    setBusy(true)
    try {
      const table = await kubeJSON<Table>(cluster, 'GET', listPath(kind, namespace), { accept: TableAccept, signal: c.signal, query: { limit: 500, continue: more } })
      const rows = table.rows ?? []
      setListed(prev => ({ table, rows: more && prev ? [...prev.rows, ...rows] : rows, next: table.metadata?.continue || undefined }))
      setError('')
    } catch (err) {
      if (!c.signal.aborted) setError(errorText(err))
    } finally {
      if (!c.signal.aborted) setBusy(false)
    }
  }
  useEffect(() => {
    setListed(null)
    void load()
    return () => controller.current?.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster, kind.id, namespace, round])

  const columns = useMemo<Column<TableRow>[]>(() => {
    const defs = listed?.table.columnDefinitions ?? []
    const out: Column<TableRow>[] = []
    if (kind.namespaced && !namespace) {
      out.push({ key: 'namespace', header: t('Namespace'), width: '14%', value: r => r.object?.metadata?.namespace ?? '' })
    }
    defs.forEach((d, i) => {
      if (d.priority !== 0 && !kind.wide?.includes(d.name)) return
      const name = d.name === 'Name'
      const header = columnWords[d.name] ? t(columnWords[d.name]) : d.name
      // an age sorts by when the object was made, youngest first, rather than by its words (5d, 3h)
      const created = (r: TableRow) => Date.parse(r.object?.metadata?.creationTimestamp ?? '')
      out.push({
        key: 'c' + i, header, primary: name, searchable: name || kind.id === 'events',
        value: d.name === 'Age' ? r => (Number.isNaN(created(r)) ? null : -created(r)) : r => cellText(r.cells[i]),
        render: r => {
          const text = cellText(r.cells[i])
          if (name) {
            const meta = r.object?.metadata
            return <a href={href(pagePath(cluster, kind, meta?.namespace, meta?.name ?? text))} className="mono-text">{text}</a>
          }
          if (d.name === 'Status' || (kind.id === 'events' && d.name === 'Type')) return text ? <span className={'pill-status ' + tone(text)}>{text}</span> : null
          return <span className={d.type === 'integer' || d.name === 'Age' ? 'nowrap' : undefined}>{text}</span>
        },
      })
    })
    return out
  }, [listed, kind, namespace, cluster, t])

  const open = (r: TableRow) => {
    const meta = r.object?.metadata
    if (meta?.name) navigate(href(pagePath(cluster, kind, meta.namespace, meta.name)))
  }

  return (
    <div className="page-stack">
      <PageHeader title={t(kind.label)} />
      <DataTable label={t(kind.label)} rows={listed?.rows} loading={!listed && !error} error={!listed ? error : undefined} columns={columns}
        rowKey={r => r.object?.metadata?.uid ?? (r.object?.metadata?.namespace ?? '') + '/' + (r.object?.metadata?.name ?? cellText(r.cells[0]))}
        urlState onRowClick={open} pageSize={100}
        searchPlaceholder={kind.id === 'events' ? t('Search events') : t('Search by name')}
        filters={kind.namespaced ? <NamespacePicker cluster={cluster} /> : undefined}
        actions={<button type="button" className="button btn-sm" disabled={busy} onClick={() => setRound(n => n + 1)}><Icon name="refresh-cw" size="xs" /><span>{t('Refresh')}</span></button>}
        empty={<EmptyState icon={kind.icon} title={t('Nothing of this kind here')}>{namespace ? t('Choose another namespace, or all of them.') : undefined}</EmptyState>} />
      {listed && error && <p className="operation-error" role="alert">{error}</p>}
      {listed?.next && (
        <button type="button" className="button load-more" disabled={busy} onClick={() => void load(listed.next)}>{t('Load more')}</button>
      )}
    </div>
  )
}

// ---- an object's page

export function ObjectPage({ cluster, kind: kindId, namespace, name }: { cluster: string; kind: string; namespace?: string; name: string }) {
  const { t } = useI18n()
  const kind = kindOf(kindId)
  if (!kind) return <ClusterPage cluster={cluster} kind={kindId} />
  const listTo = kubePath(cluster, '/' + kind.id) + (namespace ? '?namespace=' + encodeURIComponent(namespace) : '')
  return (
    <ClusterFrame cluster={cluster} kind={kind.id} trail={[{ label: t(kind.label), to: listTo }, ...(namespace ? [{ label: namespace }] : []), { label: name }]}>
      <ObjectView key={[cluster, kind.id, namespace, name].join('/')} cluster={cluster} kind={kind} namespace={namespace} name={name} listTo={listTo} />
    </ClusterFrame>
  )
}

function ObjectView({ cluster, kind, namespace, name, listTo }: { cluster: string; kind: Kind; namespace?: string; name: string; listTo: string }) {
  const { t, format } = useI18n()
  const path = objectPath(kind, namespace, name)
  const [obj, setObj] = useState<KubeObject | null>(null)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()

  async function load() {
    try {
      setObj(await kubeJSON<KubeObject>(cluster, 'GET', path))
      setError('')
    } catch (err) {
      setError(errorText(err))
    }
  }
  useEffect(() => { void load() }, [path])

  async function act(run: () => Promise<void>) {
    setBusy(true)
    try {
      await run()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  async function apply() {
    if (editing === null) return
    let body: unknown
    try {
      body = JSON.parse(editing)
    } catch (err) {
      toast(t('The object is not valid JSON: {problem}', { problem: errorText(err) }), 'danger')
      return
    }
    await act(async () => {
      setObj(await kubeJSON<KubeObject>(cluster, 'PUT', path, { body }))
      setEditing(null)
      toast(t('{name} applied', { name }))
    })
  }

  function remove() {
    confirm({
      title: t('Delete {kind} {name}?', { kind: kind.kind, name }),
      consequence: t('The cluster deletes it, as kubectl delete would. The request is on the record.'),
      confirmLabel: t('Delete'),
      run: async () => {
        await kubeFetch(cluster, 'DELETE', path)
        toast(t('{name} deleted', { name }))
        navigate(href(listTo))
      },
    })
  }

  async function scale() {
    const replicas = String((obj?.spec as { replicas?: number } | undefined)?.replicas ?? 1)
    const next = await ask({ title: t('Scale {name}', { name }), label: t('Replicas'), value: replicas, confirmLabel: t('Scale') })
    if (next === null) return
    const n = Number(next)
    if (!Number.isInteger(n) || n < 0) {
      toast(t('Replicas are a whole number, 0 or more'), 'danger')
      return
    }
    await act(async () => {
      await kubeJSON(cluster, 'PATCH', path + '/scale', { body: { spec: { replicas: n } }, contentType: 'application/merge-patch+json' })
      toast(t('{name} scaled to {count}', { name, count: n }))
      await load()
    })
  }

  async function restart() {
    await act(async () => {
      const patch = { spec: { template: { metadata: { annotations: { 'kubectl.kubernetes.io/restartedAt': new Date().toISOString() } } } } }
      setObj(await kubeJSON<KubeObject>(cluster, 'PATCH', path, { body: patch, contentType: 'application/merge-patch+json' }))
      toast(t('{name} is restarting', { name }))
    })
  }

  const yaml = useMemo(() => (obj ? toYAML(forReading(obj)) : ''), [obj])
  const created = obj?.metadata.creationTimestamp
  const podPath = kind.id === 'pods' ? kubePath(cluster, '/pods/' + enc(namespace ?? '') + '/' + enc(name)) : ''

  if (error && !obj) return <p className="operation-error" role="alert">{error}</p>
  if (!obj) return null
  return (
    <article className="kube-object">
      <header className="page-heading">
        <div className="page-heading-copy">
          <div className="page-heading-title">
            <h1 className="mono-text">{name}</h1>
            <span className="pill-status neutral">{kind.kind}</span>
          </div>
          <p className="page-subtitle">
            {namespace && <>{t('In namespace {namespace}', { namespace })} · </>}
            {created && <time dateTime={created} title={format.dateTime(created)}>{t('created {when}', { when: format.relative(created) })}</time>}
          </p>
        </div>
        <div className="page-actions">
          {podPath && <a className="button" href={href(podPath + '/logs')}><Icon name="scroll-text" size="xs" /><span>{t('Logs')}</span></a>}
          {podPath && <a className="button" href={href(podPath + '/terminal')}><Icon name="terminal" size="xs" /><span>{t('Terminal')}</span></a>}
          {podPath && <a className="button" href={href(podPath + '/files')}><Icon name="folder" size="xs" /><span>{t('Files')}</span></a>}
          {kind.scale && <button type="button" className="button" disabled={busy} onClick={() => void scale()}><Icon name="arrow-up-down" size="xs" /><span>{t('Scale')}</span></button>}
          {kind.restart && <button type="button" className="button" disabled={busy} onClick={() => void restart()}><Icon name="refresh-cw" size="xs" /><span>{t('Restart')}</span></button>}
          {editing === null && <button type="button" className="button" disabled={busy} onClick={() => setEditing(JSON.stringify(forReading(obj), null, 2))}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
          <button type="button" className="button danger" disabled={busy} onClick={remove}><Icon name="trash" size="xs" /><span>{t('Delete')}</span></button>
        </div>
      </header>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {kind.id === 'pods' && <Containers pod={obj} podPath={podPath} />}
      {editing === null
        ? (
          <section className="kube-section">
            <header>
              <h2>YAML</h2>
              <button type="button" className="button btn-sm" onClick={() => void copyText(yaml, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
              <button type="button" className="button btn-sm" onClick={() => void load()}><Icon name="refresh-cw" size="xs" /><span>{t('Refresh')}</span></button>
            </header>
            <pre className="kube-yaml" tabIndex={0}>{yaml}</pre>
          </section>
        )
        : (
          <section className="kube-section">
            <header>
              <h2>{t('Edit as JSON')}</h2>
              <span className="muted-text">{t('Applied as it is (an update, as kubectl replace sends): the cluster refuses it if the object changed since it was read. The request keeps the body on the record, a Secret\'s values left out.')}</span>
            </header>
            <textarea className="mono-textarea kube-editor" value={editing} spellCheck={false} aria-label={t('The object, as JSON')} onChange={e => setEditing(e.target.value)} />
            <div className="kube-editor-actions">
              <button type="button" className="button" disabled={busy} onClick={() => setEditing(null)}>{t('Cancel')}</button>
              <button type="button" className="button primary" disabled={busy} onClick={() => void apply()}>{t('Apply')}</button>
            </div>
          </section>
        )}
      {confirmDialog}
      {askDialog}
    </article>
  )
}

function Containers({ pod, podPath }: { pod: KubeObject; podPath: string }) {
  const { t } = useI18n()
  const list = containersOf(pod)
  return (
    <section className="kube-section">
      <header><h2>{t('Containers')}</h2></header>
      <table className="mini-table">
        <thead><tr><th>{t('Name')}</th><th>{t('Image')}</th><th>{t('State')}</th><th>{t('Ready')}</th><th>{t('Restarts')}</th><th /></tr></thead>
        <tbody>
          {list.map(c => (
            <tr key={c.name}>
              <td className="mono-text">{c.name}{c.init && <small className="muted-text"> · {t('init')}</small>}</td>
              <td className="mono-text">{c.image}</td>
              <td>{stateOf(c.status)}</td>
              <td>{c.status?.ready ? t('Yes') : t('No')}</td>
              <td>{c.status?.restartCount ?? 0}</td>
              <td className="file-actions">
                <a href={href(podPath + '/logs?container=' + encodeURIComponent(c.name))}>{t('Logs')}</a>
                {!c.init && <a href={href(podPath + '/terminal?container=' + encodeURIComponent(c.name))}>{t('Terminal')}</a>}
                {!c.init && <a href={href(podPath + '/files?container=' + encodeURIComponent(c.name))}>{t('Files')}</a>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  )
}

// usePod reads a pod, for its containers.
function usePod(cluster: string, namespace: string, pod: string) {
  const [obj, setObj] = useState<KubeObject | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    const c = new AbortController()
    kubeJSON<KubeObject>(cluster, 'GET', '/api/v1/namespaces/' + enc(namespace) + '/pods/' + enc(pod), { signal: c.signal })
      .then(setObj, err => { if (!c.signal.aborted) setError(errorText(err)) })
    return () => c.abort()
  }, [cluster, namespace, pod])
  return { pod: obj, error }
}

// ---- a pod's logs

const tails = [100, 500, 1000, 5000, 0] // 0: all of it
const keptLog = 4 << 20 // what a followed log keeps in the page, at most: its end

export function PodLogsPage({ cluster, namespace, pod }: { cluster: string; namespace: string; pod: string }) {
  const { t } = useI18n()
  const podPath = kubePath(cluster, '/pods/' + enc(namespace) + '/' + enc(pod))
  return (
    <ClusterFrame cluster={cluster} kind="pods"
      trail={[{ label: t('Pods'), to: kubePath(cluster, '/pods') + '?namespace=' + encodeURIComponent(namespace) }, { label: namespace }, { label: pod, to: podPath }, { label: t('Logs') }]}>
      <PodLogs key={[cluster, namespace, pod].join('/')} cluster={cluster} namespace={namespace} pod={pod} />
    </ClusterFrame>
  )
}

function PodLogs({ cluster, namespace, pod }: { cluster: string; namespace: string; pod: string }) {
  const { t, format } = useI18n()
  const { pod: obj, error: podError } = usePod(cluster, namespace, pod)
  const containers = obj ? containersOf(obj) : []
  const wanted = useQueryParam('container')
  const container = wanted || containers[0]?.name || ''
  const previous = useQueryParam('previous') === '1'
  const [tail, setTail] = useState(500)
  const [timestamps, setTimestamps] = useState(false)
  const [follow, setFollow] = useState(false)
  const [wrap, setWrap] = useState(true)
  const [find, setFind] = useState('')
  const [text, setText] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [round, setRound] = useState(0)
  const view = useRef<HTMLPreElement>(null)
  const path = '/api/v1/namespaces/' + enc(namespace) + '/pods/' + enc(pod) + '/log'
  const query = (all: boolean) => ({ container, previous: previous || undefined, timestamps: timestamps || undefined, tailLines: !all && tail ? tail : undefined })

  useEffect(() => {
    if (!container) return
    const c = new AbortController()
    setText(null)
    setError('')
    void (async () => {
      try {
        const resp = await kubeFetch(cluster, 'GET', path, { accept: 'text/plain, */*', signal: c.signal, query: { ...query(false), follow: follow || undefined } })
        if (!follow || !resp.body) {
          setText(await resp.text())
          return
        }
        const reader = resp.body.getReader()
        const decoder = new TextDecoder()
        let got = ''
        setText('')
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          got += decoder.decode(value, { stream: true })
          if (got.length > keptLog) got = got.slice(got.indexOf('\n', got.length - keptLog) + 1)
          setText(got)
        }
        setFollow(false) // the cluster ended it: the container stopped, say
      } catch (err) {
        if (!c.signal.aborted) setError(errorText(err))
      }
    })()
    return () => c.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster, path, container, previous, tail, timestamps, follow, round])

  // following, the view stays at the end unless the person scrolled up
  useEffect(() => {
    const el = view.current
    if (el && follow && el.scrollHeight - el.scrollTop - el.clientHeight < 80) el.scrollTop = el.scrollHeight
  }, [text, follow])

  const lines = useMemo(() => (text ?? '').split('\n').filter((l, i, all) => l !== '' || i < all.length - 1), [text])
  const q = find.trim().toLowerCase()
  const shown = q ? lines.filter(l => l.toLowerCase().includes(q)) : lines

  async function download() {
    try {
      const resp = await kubeFetch(cluster, 'GET', path, { accept: 'text/plain, */*', query: query(true) })
      const url = URL.createObjectURL(await resp.blob())
      const a = document.createElement('a')
      a.href = url
      a.download = pod + '-' + container + (previous ? '-previous' : '') + '.log'
      a.click()
      window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  return (
    <div className="page-stack kube-logs-page">
      <div className="kube-toolbar">
        <label>
          <span className="sr-only">{t('Container')}</span>
          <select value={container} aria-label={t('Container')} onChange={e => setQuery({ container: e.target.value })}>
            {containers.map(c => <option key={c.name} value={c.name}>{c.name}{c.init ? ' (' + t('init') + ')' : ''}</option>)}
          </select>
        </label>
        <label>
          <span className="sr-only">{t('Lines')}</span>
          <select value={tail} aria-label={t('Lines')} onChange={e => setTail(Number(e.target.value))}>
            {tails.map(n => <option key={n} value={n}>{n ? t('Last {count} lines', { count: format.number(n) }) : t('All lines')}</option>)}
          </select>
        </label>
        <label className="check-line"><input type="checkbox" checked={previous} onChange={e => setQuery({ previous: e.target.checked ? '1' : null })} /> {t('Previous container')}</label>
        <label className="check-line"><input type="checkbox" checked={timestamps} onChange={e => setTimestamps(e.target.checked)} /> {t('Timestamps')}</label>
        <label className="check-line"><input type="checkbox" checked={wrap} onChange={e => setWrap(e.target.checked)} /> {t('Wrap lines')}</label>
        <span className="toolbar-gap" />
        <input type="search" className="filter-input" value={find} placeholder={t('Search the log')} aria-label={t('Search the log')} onChange={e => setFind(e.target.value)} />
        <button type="button" className="button btn-sm" aria-pressed={follow} disabled={previous} onClick={() => setFollow(f => !f)}>
          <Icon name={follow ? 'pause' : 'play'} size="xs" /><span>{follow ? t('Stop following') : t('Follow')}</span>
        </button>
        <button type="button" className="button btn-sm" disabled={follow} onClick={() => setRound(n => n + 1)}><Icon name="refresh-cw" size="xs" /><span>{t('Refresh')}</span></button>
        <button type="button" className="button btn-sm" disabled={!container} onClick={() => void download()}><Icon name="download" size="xs" /><span>{t('Download')}</span></button>
      </div>
      {(podError || error) && <p className="operation-error" role="alert">{podError || error}</p>}
      {q && <p className="muted-text" role="status">{t('{count} of {total} lines match', { count: format.number(shown.length), total: format.number(lines.length) })}</p>}
      <pre ref={view} className={'kube-log' + (wrap ? ' wrap' : '')} tabIndex={0} aria-label={t('Logs of {container}', { container })} aria-busy={text === null}>
        {text === null && !error
          ? t('Loading…')
          : shown.length === 0
            ? <span className="muted-text">{q ? t('No line matches.') : t('The log is empty.')}</span>
            : q ? shown.map((l, i) => <Line key={i} text={l} find={q} />) : text}
      </pre>
    </div>
  )
}

function Line({ text, find }: { text: string; find: string }) {
  if (!find) return <>{text + '\n'}</>
  const at = text.toLowerCase().indexOf(find)
  return <>{text.slice(0, at)}<mark>{text.slice(at, at + find.length)}</mark>{text.slice(at + find.length) + '\n'}</>
}

// ---- a pod's files

export function PodFilesPage({ cluster, namespace, pod }: { cluster: string; namespace: string; pod: string }) {
  const { t } = useI18n()
  const podPath = kubePath(cluster, '/pods/' + enc(namespace) + '/' + enc(pod))
  return (
    <ClusterFrame cluster={cluster} kind="pods"
      trail={[{ label: t('Pods'), to: kubePath(cluster, '/pods') + '?namespace=' + encodeURIComponent(namespace) }, { label: namespace }, { label: pod, to: podPath }, { label: t('Files') }]}>
      <PodFiles key={[cluster, namespace, pod].join('/')} cluster={cluster} namespace={namespace} pod={pod} />
    </ClusterFrame>
  )
}

type PodListing = { path: string; entries: FileEntry[]; more?: boolean; session: string }
type Sending = { name: string; size: number; sent: number; left: number }

// PodFiles browses a container's files as the machines' file manager does: open a directory, download a
// file, upload files (chosen or dropped, one after another, each with its progress). A container speaks no
// SFTP, so each is a command Beacon runs in it (sh with stat or ls, cat, head), as kubectl cp runs tar
// there: a recorded session in the pod, and each file moved a file transfer. A container without a shell
// cannot be browsed, and the page says so.
function PodFiles({ cluster, namespace, pod }: { cluster: string; namespace: string; pod: string }) {
  const { t, format } = useI18n()
  const { pod: obj, error: podError } = usePod(cluster, namespace, pod)
  const containers = obj ? containersOf(obj).filter(c => !c.init) : []
  const container = useQueryParam('container') || containers[0]?.name || ''
  const [path, setPath] = useState('')
  const [listing, setListing] = useState<PodListing | null>(null)
  const [error, setError] = useState<{ code: string; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [sending, setSending] = useState<Sending | null>(null)
  const [dropping, setDropping] = useState(false)
  const stop = useRef<AbortController | null>(null)
  const upload = useRef<HTMLInputElement>(null)
  const base = '/kubernetes/clusters/' + enc(cluster) + '/pods/' + enc(namespace) + '/' + enc(pod) + '/files'

  async function load(p: string) {
    setBusy(true)
    setError(null)
    try {
      const l = await api.get<PodListing>(base, { query: { container, path: p } })
      setListing(l)
      setPath(l.path)
    } catch (err) {
      setError({ code: err instanceof ApiError ? err.code : '', text: errorText(err) })
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => {
    setListing(null)
    if (container) void load('')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [container])

  // send uploads the files into the directory shown, one after another, until one fails or the person cancels.
  async function send(files: File[]) {
    if (files.length === 0 || stop.current || !listing) return
    const dir = listing.path
    const ctl = new AbortController()
    stop.current = ctl
    let done = 0
    try {
      for (const [i, file] of files.entries()) {
        setSending({ name: file.name, size: file.size, sent: 0, left: files.length - i - 1 })
        await putFile(apiURL(base + '/content', { container, path: join(dir, file.name) }), file,
          sent => setSending({ name: file.name, size: file.size, sent, left: files.length - i - 1 }), ctl.signal)
        done++
      }
      toast(files.length === 1 ? t('Uploaded {name}', { name: files[0].name }) : t('Uploaded {count} files', { count: done }))
    } catch (err) {
      toast(ctl.signal.aborted ? t('Upload cancelled; {count} files uploaded before it', { count: done }) : errorText(err), ctl.signal.aborted ? 'info' : 'danger')
    } finally {
      stop.current = null
      setSending(null)
      await load(dir)
    }
  }

  const parent = path.replace(/\/[^/]+\/?$/, '') || '/'
  const dragging = (e: DragEvent) => e.dataTransfer.types.includes('Files')
  return (
    <div className={'page-stack file-drop' + (dropping ? ' over' : '')}
      onDragOver={e => { if (!dragging(e) || !listing) return; e.preventDefault(); setDropping(true) }}
      onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropping(false) }}
      onDrop={e => { if (!dragging(e) || !listing) return; e.preventDefault(); setDropping(false); void send([...e.dataTransfer.files]) }}>
      <div className="file-toolbar">
        <label>
          <span className="sr-only">{t('Container')}</span>
          <select value={container} aria-label={t('Container')} onChange={e => setQuery({ container: e.target.value })}>
            {containers.map(c => <option key={c.name} value={c.name}>{c.name}</option>)}
          </select>
        </label>
        <form onSubmit={e => { e.preventDefault(); void load(path) }} className="file-path">
          <button type="button" className="button btn-sm icon-only" aria-label={t('Up')} onClick={() => void load(parent)} disabled={!listing || path === '/'}><Icon name="arrow-up" size="xs" /></button>
          <input value={path} aria-label={t('Path')} spellCheck={false} placeholder={t('The container\'s working directory')} onChange={e => setPath(e.target.value)} />
          <button type="submit" className="button btn-sm icon-only" aria-label={t('Refresh')} title={t('Refresh')} disabled={busy || !container}><Icon name="refresh-cw" size="xs" /></button>
        </form>
        <button type="button" className="button btn-sm" onClick={() => upload.current?.click()} disabled={!!sending || !listing} title={t('Or drop files here')}><Icon name="upload" size="xs" /><span>{t('Upload')}</span></button>
        <input ref={upload} type="file" multiple hidden onChange={e => { void send([...(e.target.files ?? [])]); e.target.value = '' }} />
      </div>
      <p className="muted-text">{t('Beacon runs a command in the container for each listing, download and upload (sh with stat or ls, cat, head), as kubectl cp runs tar there: each is a recorded session in the pod, and each file moved a file transfer.')}</p>
      {sending && (
        <div className="file-progress" role="status">
          <span className="file-progress-name">{t('Uploading {name}', { name: sending.name })}{sending.left > 0 ? ' · ' + t('{count} more to go', { count: sending.left }) : ''}</span>
          <progress max={sending.size || 1} value={sending.sent} />
          <span className="muted-text">{size(sending.sent)} / {size(sending.size)}</span>
          <button type="button" className="button btn-sm" onClick={() => stop.current?.abort()}>{t('Cancel')}</button>
        </div>
      )}
      {dropping && listing && <p className="file-drop-hint">{t('Drop the files to upload them to {path}', { path: listing.path })}</p>}
      {podError && <p className="operation-error" role="alert">{podError}</p>}
      {error && (error.code === 'kube.no_shell'
        ? (
          <div className="check-result bad" role="alert">
            <Icon name="circle-alert" size="xs" />
            <div className="check-result-body">
              <strong>{t('This container cannot be browsed')}</strong>
              <p>{t('It has no shell, or not the commands the file manager runs in it (sh, stat or ls, cat, head), as a distroless or scratch image has none: kubectl cp cannot copy from it either. Add an ephemeral container with a shell (kubectl debug), or use the image\'s own tools.')}</p>
              <small>{error.text}</small>
            </div>
          </div>
        )
        : <p className="operation-error" role="alert">{error.text}</p>)}
      <table className="mini-table file-table">
        <thead><tr><th>{t('Name')}</th><th>{t('Size')}</th><th className="file-wide">{t('Modified')}</th><th className="file-wide">{t('Permissions')}</th><th /></tr></thead>
        <tbody>
          {(listing?.entries ?? []).map(f => (
            <tr key={f.name}>
              <td>
                {f.type === 'dir'
                  ? <button type="button" className="link-button" onClick={() => void load(join(path, f.name))}><Icon name="folder" size="xs" /> {f.name}</button>
                  : <span title={f.name}><Icon name={f.type === 'link' ? 'external-link' : 'scroll-text'} size="xs" /> {f.name}</span>}
              </td>
              <td>{f.type === 'dir' || !f.mode ? '' : size(f.size)}</td>
              <td className="file-wide">{f.modified ? format.dateTime(f.modified) : ''}</td>
              <td className="file-wide"><code className="mono-text">{f.mode}</code></td>
              <td className="file-actions">
                {f.type === 'file' && <a className="button btn-sm icon-only" aria-label={t('Download {name}', { name: f.name })} title={t('Download {name}', { name: f.name })} href={apiURL(base + '/content', { container, path: join(path, f.name) })} download={f.name}><Icon name="download" size="xs" /></a>}
              </td>
            </tr>
          ))}
          {listing && listing.entries.length === 0 && <tr><td colSpan={5} className="muted-text">{t('The directory is empty.')}</td></tr>}
          {!listing && busy && <tr><td colSpan={5} className="muted-text">{t('Loading…')}</td></tr>}
        </tbody>
      </table>
      {listing?.more && <p className="muted-text">{t('The directory holds more than {count} entries; the first are shown.', { count: format.number(10000) })}</p>}
      {listing && <p className="muted-text"><a href={href('/sessions/' + enc(listing.session))}>{t('The session that read it')}</a></p>}
    </div>
  )
}

// ---- a shell in a pod

export function PodTerminalPage({ cluster, namespace, pod }: { cluster: string; namespace: string; pod: string }) {
  const { t } = useI18n()
  const me = useMe()
  const podPath = kubePath(cluster, '/pods/' + enc(namespace) + '/' + enc(pod))
  const { pod: obj, error: podError } = usePod(cluster, namespace, pod)
  const containers = obj ? containersOf(obj).filter(c => !c.init) : []
  const wanted = useQueryParam('container')
  const container = wanted || containers[0]?.name || ''
  const [command, setCommand] = useState('sh')
  const [running, setRunning] = useState(['sh'])
  const [key, setKey] = useState(0)
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const [session, setSession] = useState('')
  const [prefs] = useTerminalPrefs()
  const view = useClusterView(cluster)
  const statusText: Record<string, string> = { connecting: t('Connecting…'), connected: t('Connected'), closed: t('Closed'), error: t('Failed') }

  // once connected, find the session Beacon records, to replay it; it stays named after the shell ends
  useEffect(() => setSession(''), [key, container])
  useEffect(() => {
    if (event.status !== 'connected') return
    const c = new AbortController()
    const timer = window.setTimeout(() => {
      api.get<{ sessions: Session[] }>('/sessions', { signal: c.signal, query: { machine: 'cluster:' + cluster, state: 'live', kind: 'kube_exec', limit: 50 } })
        .then(r => {
          const mine = r.sessions.find(s => s.agent === me.name && (s.account ?? '').startsWith(namespace + '/' + pod + '/' + container))
          if (mine) setSession(mine.id)
        }, () => undefined)
    }, 400)
    return () => { window.clearTimeout(timer); c.abort() }
  }, [event.status, key, cluster, namespace, pod, container, me.name])

  function connect() {
    const words = command.trim().split(/\s+/).filter(Boolean)
    setRunning(words.length ? words : ['sh'])
    setKey(k => k + 1)
  }

  const ready = !!container && view.data?.use
  return (
    <div className="kube-terminal">
      <div className="kube-terminal-head">
        <Crumbs cluster={cluster} trail={[{ label: t('Pods'), to: kubePath(cluster, '/pods') + '?namespace=' + encodeURIComponent(namespace) }, { label: namespace }, { label: pod, to: podPath }, { label: t('Terminal') }]} />
      </div>
      <form className="terminal-toolbar" onSubmit={e => { e.preventDefault(); connect() }}>
        <label>
          <span className="sr-only">{t('Container')}</span>
          <select value={container} aria-label={t('Container')} onChange={e => setQuery({ container: e.target.value })}>
            {containers.map(c => <option key={c.name} value={c.name}>{c.name}</option>)}
          </select>
        </label>
        <label>
          <span className="sr-only">{t('Command')}</span>
          <input className="mono-input" value={command} size={18} aria-label={t('Command')} spellCheck={false} onChange={e => setCommand(e.target.value)} />
        </label>
        <button type="submit" className="button btn-sm"><Icon name="refresh-cw" size="xs" /><span>{t('Reconnect')}</span></button>
        <span className={'pill-status ' + (event.status === 'connected' ? 'success' : event.status === 'error' ? 'danger' : 'neutral')}>{statusText[event.status]}</span>
        {event.status === 'closed' && event.exit !== undefined && <span className={'exit ' + (event.exit === 0 ? 'ok' : 'bad')}>{t('exit {code}', { code: event.exit })}</span>}
        <span className="toolbar-gap" />
        {session
          ? <a href={href('/sessions/' + enc(session))} className="muted-text">{session}</a>
          : <a href={href('/sessions?machine=' + enc('cluster:' + cluster))} className="muted-text">{t('Sessions in its pods')}</a>}
      </form>
      {(podError || view.error) && <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{podError || errorText(view.error)}</span></div>}
      {view.data && !view.data.use && <div className="terminal-banner" role="alert"><Icon name="shield" size="xs" /><span>{t('You may not use this cluster')}</span></div>}
      {event.status === 'error' && event.error && (
        <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{event.error.text}</span></div>
      )}
      <div className="terminal-stage">
        {ready && (
          <div className="terminal-slot">
            <Terminal machine={'cluster:' + cluster} pod={{ cluster, namespace, pod, container, command: running }} csrf={csrf()} connectKey={key}
              fontSize={prefs.font_size || defaultFontSize} fontFamily={prefs.font_family} theme={prefs.theme}
              label={t('Terminal in pod {pod}', { pod })}
              failedText={t('The shell could not open: Beacon or the cluster refused it, or the container has no {command}. The cluster\'s latest requests say why.', { command: running[0] })}
              onEvent={setEvent} />
          </div>
        )}
        {!obj && !podError && <p className="muted-text">{t('Loading…')}</p>}
      </div>
    </div>
  )
}
