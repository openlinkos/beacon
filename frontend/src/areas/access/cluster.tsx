// A Kubernetes cluster's objects in the console, the way Headlamp, Lens or the Kubernetes Dashboard show them: on
// the cluster's page the kinds at the left and one kind's objects at the right (/clusters/NAME/KIND, narrowed by
// namespace and by name), and an object on a page of its own over it (/clusters/NAME/KIND/NAMESPACE/OBJECT): what
// it is, its YAML and its events, and of a pod also its logs, a shell in it and its files (through the REST API's
// file manager, which runs its commands in the container through the same proxy). It is edited, deleted, scaled
// and restarted there. An event is a record: it unfolds in the list. The list of clusters is clusters.tsx.
//
// Every request goes through Beacon's Kubernetes proxy as the person signed in (kube.ts): the access
// rules decide whether they may use the cluster, the credential Beacon keeps reaches it, and each request
// is on the record as kubectl's are, each shell a recorded session. The cluster's own RBAC decides the
// rest. Lists are read as kubectl get reads them (the API server's table), so a Secret's list carries no
// values; an object's page shows what the API answers, as kubectl get -o yaml does. Edits are JSON,
// which the API takes as it is and the record keeps with the request.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { DragEvent, FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, errorText } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { msg, useI18n } from '../../lib/i18n'
import { openRow, shut } from '../../lib/panels'
import { href, Link, navigate, Own, setQuery, useLocation, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { defaultFontSize, useTerminalPrefs } from '../../lib/terminal-prefs'
import { listAddress } from '../../navigation'
import { Card, copyText, DataTable, Dialog, EmptyState, Mark, ObjectPage, saveFile, SkeletonRows, Tag, Terminal, Tree, toast, useAsk, useConfirm, useOpen } from '../../ui'
import type { Column, MenuItem, TerminalEvent, TreeNode } from '../../ui'
import { containersOf, forReading, kindGroups, kindOf, kinds, kubeFetch, kubeJSON, listPath, objectPath, pagePath, podState, stateOf, TableAccept, toYAML } from './kube'
import type { Container, ContainerStatus, Kind, KubeObject, Table, TableRow } from './kube'
import { join, putFile } from './terminal'
import { enc } from './types'
import type { FileEntry, Session } from './types'

export type Chosen = { namespace?: string; name: string }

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

const Status = ({ text }: { text: string }) => <span className={'pill-status ' + tone(text)}>{text}</span>

// readyTone is how many of an object's copies are ready of those wanted (2/3), at a glance.
function readyTone(text: string): string {
  const [ready, wanted] = text.split('/').map(Number)
  return !(wanted >= 0) ? 'neutral' : ready >= wanted ? 'success' : ready > 0 ? 'warning' : 'danger'
}

// ---- the objects by kind

// useNamespaces lists the cluster's namespaces, for choosing one: undefined until they are read, null when the
// cluster does not let the person list them (they may still type one).
function useNamespaces(cluster: string): string[] | null | undefined {
  const [names, setNames] = useState<string[] | null>()
  useEffect(() => {
    const c = new AbortController()
    kubeJSON<{ items?: KubeObject[] }>(cluster, 'GET', '/api/v1/namespaces', { signal: c.signal })
      .then(l => setNames((l.items ?? []).map(n => n.metadata.name).sort()), () => { if (!c.signal.aborted) setNames(null) })
    return () => c.abort()
  }, [cluster])
  return names
}

function NamespacePicker({ names }: { names: string[] | null | undefined }) {
  const { t } = useI18n()
  const namespace = useQueryParam('namespace')
  const [typed, setTyped] = useState(namespace)
  if (names === null) {
    return (
      <form onSubmit={e => { e.preventDefault(); setQuery({ namespace: typed.trim() }) }}>
        <input className="filter-input" value={typed} placeholder={t('All namespaces')} aria-label={t('Namespace')} spellCheck={false} onChange={e => setTyped(e.target.value)} />
      </form>
    )
  }
  return (
    <select className="kube-namespace" value={namespace} aria-label={t('Namespace')} onChange={e => setQuery({ namespace: e.target.value })}>
      <option value="">{t('All namespaces')}</option>
      {names?.map(n => <option key={n} value={n}>{n}</option>)}
      {namespace && !names?.includes(namespace) && <option value={namespace}>{namespace}</option>}
    </select>
  )
}

// ClusterObjects is the first tab of a cluster's page. The namespace chosen is in the address and stays there under
// the page of an object; event is one a link asks for, unfolded in the list; changes grows when an object changed.
export function ClusterObjects(props: { cluster: string; kind: string; event?: Chosen; changes: number }) {
  return <Own.Provider value={false}><Workbench {...props} /></Own.Provider>
}

function Workbench({ cluster, kind: id, event, changes }: { cluster: string; kind: string; event?: Chosen; changes: number }) {
  const { t } = useI18n()
  const namespace = useQueryParam('namespace')
  const names = useNamespaces(cluster)
  const kind = kindOf(id)
  const go = (next: string) => {
    const k = kindOf(next)
    if (k) navigate(href('/clusters/' + enc(cluster) + '/' + k.id) + (k.namespaced && namespace ? '?namespace=' + enc(namespace) : ''), true)
  }
  const nodes: TreeNode[] = kindGroups.map(g => ({
    id: 'group:' + g.id, label: t(g.label),
    children: kinds.filter(k => k.group === g.id).map(k => ({ id: k.id, label: t(k.label), icon: k.icon })),
  }))
  return (
    <div className="with-side kube-bench">
      <aside className="side-list tree-pane" aria-label={t('Kinds of object')}>
        <label className="tree-select">
          <span className="sr-only">{t('Kinds of object')}</span>
          <select value={kind?.id ?? ''} onChange={e => go(e.target.value)}>
            {!kind && <option value="" />}
            {kindGroups.map(g => (
              <optgroup key={g.id} label={t(g.label)}>
                {kinds.filter(k => k.group === g.id).map(k => <option key={k.id} value={k.id}>{t(k.label)}</option>)}
              </optgroup>
            ))}
          </select>
        </label>
        <Tree nodes={nodes} selected={kind?.id} label={t('Kinds of object')} searchable={false} onSelect={go} folds={x => x.startsWith('group:')}
          remember="kinds" defaultExpanded={kindGroups.map(g => 'group:' + g.id)} />
      </aside>
      <div className="page-stack">
        {kind
          ? <ObjectList key={kind.id} cluster={cluster} kind={kind} names={names} event={event} changes={changes} />
          : <EmptyState icon="container" title={t('This kind is not shown here')}>{t('Use kubectl for it.')}</EmptyState>}
      </div>
    </div>
  )
}

const rowKey = (namespace: string | undefined, name: string) => (namespace ?? '') + '/' + name

type Listed = { rows: TableRow[]; table: Table; next?: string }

function ObjectList({ cluster, kind, names, event, changes }: { cluster: string; kind: Kind; names: string[] | null | undefined; event?: Chosen; changes: number }) {
  const { t } = useI18n()
  const chosen = useQueryParam('namespace')
  const namespace = kind.namespaced ? chosen : ''
  const events = kind.id === 'events'
  const [listed, setListed] = useState<Listed | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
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
  useEffect(() => setListed(null), [namespace])
  useEffect(() => {
    void load()
    return () => controller.current?.abort()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cluster, kind.id, namespace, changes])

  const columns = useMemo<Column<TableRow>[]>(() => {
    const defs = listed?.table.columnDefinitions ?? []
    const out: Column<TableRow>[] = []
    defs.forEach((d, i) => {
      if (d.priority !== 0 && !kind.wide?.includes(d.name)) return
      const name = d.name === 'Name'
      const header = columnWords[d.name] ? t(columnWords[d.name]) : d.name
      // an age sorts by when the object was made, youngest first, rather than by its words (5d, 3h)
      const created = (r: TableRow) => Date.parse(r.object?.metadata?.creationTimestamp ?? '')
      out.push({
        key: 'c' + i, header, primary: name || (events && d.name === 'Message'), keep: d.name === 'Status', searchable: name || events, phone: d.name === 'Restarts' ? false : undefined, align: d.type === 'integer' || d.name === 'Age' ? 'end' : undefined,
        value: d.name === 'Age' ? r => (Number.isNaN(created(r)) ? null : -created(r)) : r => cellText(r.cells[i]),
        render: r => {
          const text = cellText(r.cells[i])
          if (name) return <strong className="mono-text">{text}</strong>
          if (d.name === 'Status' || (events && d.name === 'Type')) return text ? <Status text={text} /> : null
          if (kind.scale && d.name === 'Ready') return <span className={'pill-status ' + readyTone(text)}>{text}</span>
          return <span className={d.type === 'integer' || d.name === 'Age' ? 'nowrap' : undefined}>{text}</span>
        },
      })
      if (name && kind.namespaced && !namespace) out.push({ key: 'namespace', header: t('Namespace'), width: '16%', value: r => r.object?.metadata?.namespace ?? '' })
    })
    if (events && !namespace && defs.length > 0) out.push({ key: 'namespace', header: t('Namespace'), width: '14%', value: r => r.object?.metadata?.namespace ?? '' })
    return out
  }, [listed, kind, events, namespace, t])

  const open = (r: TableRow) => {
    const meta = r.object?.metadata
    if (meta?.name) navigate(href(pagePath(cluster, kind, meta.namespace, meta.name)))
  }
  return (
    <>
      <DataTable label={t(kind.label)} rows={listed?.rows} loading={!listed && !error} error={!listed ? error : undefined} columns={columns}
        rowKey={r => rowKey(r.object?.metadata?.namespace, r.object?.metadata?.name ?? cellText(r.cells[0]))} pageSize={100}
        {...(events
          ? { expand: (r: TableRow) => <EventDetail cluster={cluster} row={r} columns={listed!.table.columnDefinitions} />, unfolded: event && rowKey(event.namespace, event.name) }
          : { onRowClick: open })}
        searchPlaceholder={events ? t('Search events') : t('Search by name')}
        filters={kind.namespaced ? <NamespacePicker names={names} /> : undefined}
        actions={<button type="button" className="button" disabled={busy} onClick={() => void load()}><Icon name="refresh-cw" size="xs" /><span>{t('Refresh')}</span></button>}
        footer={listed?.next && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void load(listed.next)}>{t('Load more')}</button>}
        empty={<EmptyState icon={kind.icon} title={t('Nothing of this kind here')} />} />
      {listed && error && <p className="operation-error" role="alert">{error}</p>}
    </>
  )
}

// EventDetail is the rest of an event: its message, how often and since when, and the object it is about.
function EventDetail({ cluster, row, columns }: { cluster: string; row: TableRow; columns: Table['columnDefinitions'] }) {
  const { t } = useI18n()
  const cell = (name: string) => cellText(row.cells[columns.findIndex(c => c.name === name)])
  const [what, name] = cell('Object').split('/')
  const kind = kinds.find(k => k.kind.toLowerCase() === what?.toLowerCase() && k.id !== 'events')
  const to = kind && name ? href(pagePath(cluster, kind, row.object?.metadata?.namespace, name)) : ''
  const fact = (label: string, text: string) => text && text !== '<none>' && <div><dt>{label}</dt><dd>{text}</dd></div>
  return (
    <>
      <pre className="mono-block">{cell('Message')}</pre>
      <dl className="facts-line">
        {fact(t('Times'), cell('Count'))}
        {fact(t('First seen'), cell('First Seen'))}
        {fact(t('Source'), cell('Source'))}
        {to && <div className="facts-end"><Link className="button btn-sm" href={to} onClick={e => { e.preventDefault(); openRow('open', () => navigate(to)) }}><Icon name={kind!.icon} size="xs" /><span>{cell('Object')}</span></Link></div>}
      </dl>
    </>
  )
}

// ---- an object's page

// KubeObjectPage is the page of one object over its cluster's, to which it goes back. A shell opened in a pod stays
// open while another tab is shown, and ends with the page.
export function KubeObjectPage({ cluster, kind, object: { namespace, name }, onChanged }: { cluster: string; kind: Kind; object: Chosen; onChanged: () => void }) {
  const { t, format } = useI18n()
  const path = objectPath(kind, namespace, name)
  const [obj, setObj] = useState<KubeObject | null>(null)
  const [error, setError] = useState('')
  const [editing, edit, closeEdit] = useOpen()
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  const tab = new URL(useLocation()).searchParams.get('tab')
  const [shell, setShell] = useState(tab === 'terminal')
  useEffect(() => { if (tab === 'terminal') setShell(true) }, [tab])
  const close = () => navigate(listAddress()?.pathname ?? href('/clusters/' + enc(cluster) + '/' + kind.id))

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

  function remove() {
    confirm({
      title: t('Delete {kind} {name}?', { kind: kind.kind, name }),
      consequence: t('The cluster deletes it, as kubectl delete does.'),
      confirmLabel: t('Delete'),
      run: async () => {
        await kubeFetch(cluster, 'DELETE', path)
        toast(t('{name} deleted', { name }))
        shut(close)
        onChanged()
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
      onChanged()
      await load()
    })
  }

  async function restart() {
    await act(async () => {
      const patch = { spec: { template: { metadata: { annotations: { 'kubectl.kubernetes.io/restartedAt': new Date().toISOString() } } } } }
      setObj(await kubeJSON<KubeObject>(cluster, 'PATCH', path, { body: patch, contentType: 'application/merge-patch+json' }))
      toast(t('{name} is restarting', { name }))
      onChanged()
    })
  }

  const yaml = useMemo(() => (obj ? toYAML(forReading(obj)) : ''), [obj])
  const created = obj?.metadata.creationTimestamp
  const pods = kind.id === 'pods'
  const pod = pods && obj ? { cluster, namespace: namespace ?? '', pod: name, containers: containersOf(obj) } : null
  const state = obj && (pods ? podState(obj) : !kind.scale && (obj.status as { phase?: string } | undefined)?.phase)
  const menu: MenuItem[] = [{ label: t('Delete'), icon: 'trash', danger: true, disabled: busy, onSelect: remove }]
  return (
    <ObjectPage title={name} back={cluster + ' · ' + t(kind.label)} onClose={close}
      mark={<Mark icon={kind.icon} size="lg" />}
      status={<>{state && <Status text={state} />}{obj && kind.scale && <Ready obj={obj} />}</>}
      meta={<>{namespace && kind.namespaced && <span>{namespace}</span>}{created && <time dateTime={created} title={format.dateTime(created)}>{t('created {when}', { when: format.relative(created) })}</time>}</>}
      menu={obj ? menu : undefined}
      actions={obj && <>
        <button type="button" className="button" disabled={busy} onClick={() => void act(load)}><Icon name="refresh-cw" size="xs" /><span>{t('Refresh')}</span></button>
        {kind.scale && <button type="button" className="button" disabled={busy} onClick={() => void scale()}><Icon name="arrow-up-down" size="xs" /><span>{t('Scale')}</span></button>}
        {kind.restart && <button type="button" className="button" disabled={busy} onClick={() => void restart()}><Icon name="play" size="xs" /><span>{t('Restart')}</span></button>}
        <button type="button" className="button" disabled={busy} aria-expanded={editing !== null} onClick={() => edit()}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
      </>}
      tabs={obj ? [
        { key: 'basic', label: t('Basic'), render: () => <ObjectBasic kind={kind} obj={obj} pod={!!pod} /> },
        { key: 'yaml', label: 'YAML', render: () => (
          <Card title={[obj.apiVersion, obj.kind ?? kind.kind].filter(Boolean).join(' · ')} actions={<button type="button" className="button btn-sm" onClick={() => void copyText(yaml, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>}>
            <pre className="kube-yaml" tabIndex={0}>{yaml}</pre>
          </Card>
        ) },
        { key: 'events', label: t('Events'), hidden: !kind.namespaced, render: () => <ObjectEvents cluster={cluster} kind={kind} namespace={namespace ?? ''} name={name} /> },
        { key: 'logs', label: t('Logs'), hidden: !pod, render: () => <PodLogs {...pod!} /> },
        { key: 'terminal', label: t('Terminal'), hidden: !pod, render: () => null },
        { key: 'files', label: t('Files'), hidden: !pod, render: () => <PodFiles {...pod!} /> },
      ] : undefined}>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {!obj && !error && <SkeletonRows rows={4} />}
      {pod && shell && <PodTerminal {...pod} shown={tab === 'terminal'} />}
      {editing && obj && <EditObject cluster={cluster} path={path} obj={obj} onApplied={o => { setObj(o); onChanged() }} onClose={closeEdit} />}
      {confirmDialog}
      {askDialog}
    </ObjectPage>
  )
}

// Ready is how many copies of a workload are ready, of those wanted.
function Ready({ obj }: { obj: KubeObject }) {
  const { t } = useI18n()
  const wanted = (obj.spec as { replicas?: number } | undefined)?.replicas ?? 1
  const text = ((obj.status as { readyReplicas?: number } | undefined)?.readyReplicas ?? 0) + '/' + wanted
  return <span className={'pill-status ' + readyTone(text)}>{t('Ready')} {text}</span>
}

type Spec = {
  nodeName?: string; type?: string; clusterIP?: string; schedule?: string; suspend?: boolean; ingressClassName?: string
  ports?: { port: number; protocol?: string; targetPort?: number | string }[]; rules?: { host?: string }[]
  template?: { spec?: { containers?: Container[] } }
}

// ObjectBasic is what matters of an object without reading its YAML: where it runs or how it is reached, its labels
// and its containers.
function ObjectBasic({ kind, obj, pod }: { kind: Kind; obj: KubeObject; pod: boolean }) {
  const { t, format } = useI18n()
  const spec = (obj.spec ?? {}) as Spec
  const status = (obj.status ?? {}) as { podIP?: string; qosClass?: string; nodeInfo?: { kubeletVersion?: string; osImage?: string } }
  const labels = Object.entries(obj.metadata.labels ?? {})
  const data = Object.keys((obj.data ?? {}) as Record<string, unknown>)
  const facts: [string, ReactNode, mono?: boolean][] = [
    [t('Type'), spec.type ?? (obj.type as string | undefined)],
    [t('Node'), spec.nodeName, true],
    [t('Address'), status.podIP ?? spec.clusterIP, true],
    [t('Ports'), spec.ports?.map(p => p.port + '/' + (p.protocol ?? 'TCP') + (p.targetPort && p.targetPort !== p.port ? ' → ' + p.targetPort : '')).join(', '), true],
    [t('Hosts'), spec.rules?.map(r => r.host).filter(Boolean).join(', '), true],
    [t('Class'), spec.ingressClassName],
    [t('Schedule'), spec.schedule, true],
    [t('Suspended'), spec.suspend && t('Yes')],
    [t('Version'), status.nodeInfo?.kubeletVersion],
    [t('Operating system'), status.nodeInfo?.osImage],
    [t('Data'), data.length > 0 && <span className="tag-list">{data.map(k => <Tag key={k} name={k} />)}</span>],
    [t('Created'), obj.metadata.creationTimestamp && format.dateTime(obj.metadata.creationTimestamp)],
    [t('Labels'), labels.length > 0 && <span className="tag-list">{labels.map(([k, v]) => <Tag key={k} name={k} value={v} />)}</span>],
  ]
  const containers = pod ? containersOf(obj) : (spec.template?.spec?.containers ?? []).map(c => ({ name: c.name, image: c.image, init: false }))
  return (
    <>
      <Card>
        <dl className="facts">
          {facts.map(([label, value, mono]) => value ? <div key={label}><dt>{label}</dt><dd className={mono ? 'fact-mono' : undefined}>{value}</dd></div> : null)}
        </dl>
      </Card>
      {containers.length > 0 && <Containers containers={containers} pod={pod} label={t(kind.label)} />}
    </>
  )
}

type KubeEvent = KubeObject & { type?: string; reason?: string; message?: string; count?: number; lastTimestamp?: string; eventTime?: string }
const seen = (e: KubeEvent): string => e.lastTimestamp || e.eventTime || e.metadata.creationTimestamp || ''

// ObjectEvents are the cluster's events about an object, the latest first.
function ObjectEvents({ cluster, kind, namespace, name }: { cluster: string; kind: Kind; namespace: string; name: string }) {
  const { t, format } = useI18n()
  const [events, setEvents] = useState<KubeEvent[]>()
  const [error, setError] = useState('')
  useEffect(() => {
    const c = new AbortController()
    kubeJSON<{ items?: KubeEvent[] }>(cluster, 'GET', '/api/v1/namespaces/' + enc(namespace) + '/events', { signal: c.signal, query: { fieldSelector: 'involvedObject.name=' + name + ',involvedObject.kind=' + kind.kind } })
      .then(l => setEvents((l.items ?? []).sort((a, b) => seen(b).localeCompare(seen(a)))), err => { if (!c.signal.aborted) setError(errorText(err)) })
    return () => c.abort()
  }, [cluster, namespace, name, kind.kind])
  const columns: Column<KubeEvent>[] = [
    { key: 'seen', header: t('Last seen'), width: '150px', value: seen, render: e => seen(e) && <time dateTime={seen(e)} title={format.dateTime(seen(e))}>{format.relative(seen(e))}</time> },
    { key: 'reason', header: t('Reason'), width: '200px', keep: true, value: e => e.reason, render: e => <span className={'pill-status ' + tone(e.type ?? '')}>{e.reason}</span> },
    { key: 'message', header: t('Message'), primary: true, value: e => e.message, render: e => <span className="kube-message">{e.message}</span> },
    { key: 'count', header: t('Times'), width: '90px', align: 'end', phone: false, value: e => e.count ?? 1 },
  ]
  return <DataTable label={t('Events')} rows={events} loading={!events && !error} error={error || undefined} columns={columns} rowKey={e => e.metadata.name} search={false} pageSize={50}
    empty={<EmptyState icon="history" title={t('No events')} />} />
}

// EditObject is an object as JSON, to change and apply, in a dialog.
function EditObject({ cluster, path, obj, onApplied, onClose }: { cluster: string; path: string; obj: KubeObject; onApplied: (o: KubeObject) => void; onClose: () => void }) {
  const { t } = useI18n()
  const [text, setText] = useState(() => JSON.stringify(forReading(obj), null, 2))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const name = obj.metadata.name
  async function apply(e: FormEvent) {
    e.preventDefault()
    let body: unknown
    try {
      body = JSON.parse(text)
    } catch (err) {
      setError(t('The object is not valid JSON: {problem}', { problem: errorText(err) }))
      return
    }
    setBusy(true)
    setError('')
    try {
      onApplied(await kubeJSON<KubeObject>(cluster, 'PUT', path, { body }))
      toast(t('{name} applied', { name }))
      onClose()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog wide tall title={t('Edit {name}', { name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)}>{t('Cancel')}</button>
        <button type="submit" form="kube-edit" className="button primary" disabled={busy}>{t('Apply')}</button>
      </>}>
      <form id="kube-edit" className="kube-fill" onSubmit={apply}>
        <p className="muted-text">{t('Replaces the object, and fails if it changed since it was read.')}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
        <textarea className="mono-textarea kube-editor" value={text} spellCheck={false} aria-label={t('The object, as JSON')} onChange={e => setText(e.target.value)} />
      </form>
    </Dialog>
  )
}

// ---- a pod

type PodContainer = { name: string; image?: string; init: boolean; status?: ContainerStatus }
type PodProps = { cluster: string; namespace: string; pod: string; containers: PodContainer[] }

// Containers are those of a pod, with their state and the way to each one's logs, shell and files when there are
// several, or those a workload's pods get.
function Containers({ containers, pod, label }: { containers: PodContainer[]; pod: boolean; label: string }) {
  const { t } = useI18n()
  const tool = (tab: string, icon: string, text: string, c: PodContainer) => (
    <button type="button" className="icon-btn" aria-label={text + ': ' + c.name} title={text} onClick={() => setQuery({ tab, container: c.name })}><Icon name={icon} size="xs" /></button>
  )
  const columns: Column<PodContainer>[] = [
    { key: 'name', header: t('Container'), primary: true, width: '26%', render: c => <span className="machine-title"><strong>{c.name}</strong>{c.init && <Tag name={t('init')} />}</span> },
    { key: 'image', header: t('Image'), render: c => <code className="mono-text cell-clip" title={c.image}>{c.image}</code> },
    ...(pod ? [
      { key: 'state', header: t('State'), width: '200px', value: c => stateOf(c.status), render: c => c.status ? <span className={'pill-status ' + containerTone(c.status)}>{stateOf(c.status)}</span> : <span className="muted-text">–</span> },
      { key: 'restarts', header: t('Restarts'), width: '100px', align: 'end', value: c => c.status?.restartCount ?? 0 },
      ...(containers.length > 1 ? [{
        key: 'tools', header: '', align: 'end', width: '120px', sortable: false, searchable: false, className: 'row-does',
        render: c => <>
          {tool('logs', 'scroll-text', t('Logs'), c)}
          {!c.init && tool('terminal', 'terminal', t('Terminal'), c)}
          {!c.init && tool('files', 'folder', t('Files'), c)}
        </>,
      } as Column<PodContainer>] : []),
    ] as Column<PodContainer>[] : []),
  ]
  return <DataTable label={t('Containers') + ': ' + label} rows={containers} columns={columns} rowKey={c => c.name} search={false} pageSize={0} />
}

// containerTone is how a container's state reads: one that waits or ended badly stands out.
function containerTone(s: ContainerStatus): string {
  if (s.state?.running) return s.ready ? 'success' : 'warning'
  return s.state?.terminated?.exitCode === 0 ? 'neutral' : tone(stateOf(s).split(' · ')[1] ?? '') === 'danger' ? 'danger' : 'warning'
}

// ContainerChoice picks one of a pod's containers, when it has several.
function ContainerChoice({ containers, value }: { containers: PodContainer[]; value: string }) {
  const { t } = useI18n()
  if (containers.length < 2) return null
  return (
    <select value={value} aria-label={t('Container')} onChange={e => setQuery({ container: e.target.value })}>
      {containers.map(c => <option key={c.name} value={c.name}>{c.name}{c.init ? ' (' + t('init') + ')' : ''}</option>)}
    </select>
  )
}

// ---- a pod's logs

const tails = [100, 500, 1000, 5000, 0] // 0: all of it
const keptLog = 4 << 20 // what a followed log keeps in the page, at most: its end

function PodLogs({ cluster, namespace, pod, containers }: PodProps) {
  const { t, format } = useI18n()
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

  // following, the view stays at the end until the person scrolls up, and again once they are back at the end
  const atEnd = useRef(true)
  useLayoutEffect(() => {
    const el = view.current
    if (el && follow && atEnd.current) el.scrollTop = el.scrollHeight
  }, [text, find, wrap, follow])

  const lines = useMemo(() => (text ?? '').split('\n').filter((l, i, all) => l !== '' || i < all.length - 1), [text])
  const q = find.trim().toLowerCase()
  const shown = q ? lines.filter(l => l.toLowerCase().includes(q)) : lines

  async function download() {
    try {
      const resp = await kubeFetch(cluster, 'GET', path, { accept: 'text/plain, */*', query: query(true) })
      saveFile(await resp.blob(), pod + '-' + container + (previous ? '-previous' : '') + '.log')
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  return (
    <section className="card kube-fill">
      <div className="kube-toolbar">
        <ContainerChoice containers={containers} value={container} />
        <select value={tail} aria-label={t('Lines')} onChange={e => setTail(Number(e.target.value))}>
          {tails.map(n => <option key={n} value={n}>{n ? t('Last {count} lines', { count: format.number(n) }) : t('All lines')}</option>)}
        </select>
        <input type="search" className="filter-input" value={find} placeholder={t('Search the log')} aria-label={t('Search the log')} onChange={e => setFind(e.target.value)} />
        <button type="button" className="button btn-sm" aria-pressed={follow} disabled={previous} onClick={() => { atEnd.current = true; setFollow(f => !f) }}>
          <Icon name={follow ? 'pause' : 'play'} size="xs" /><span>{follow ? t('Stop following') : t('Follow')}</span>
        </button>
        <button type="button" className="button btn-sm icon-only" disabled={follow} aria-label={t('Refresh')} title={t('Refresh')} onClick={() => setRound(n => n + 1)}><Icon name="refresh-cw" size="xs" /></button>
        <button type="button" className="button btn-sm icon-only" disabled={!container} aria-label={t('Download')} title={t('Download')} onClick={() => void download()}><Icon name="download" size="xs" /></button>
      </div>
      <div className="kube-toolbar">
        <label className="check-line"><input type="checkbox" checked={previous} onChange={e => setQuery({ previous: e.target.checked ? '1' : null })} /> {t('Previous container')}</label>
        <label className="check-line"><input type="checkbox" checked={timestamps} onChange={e => setTimestamps(e.target.checked)} /> {t('Timestamps')}</label>
        <label className="check-line"><input type="checkbox" checked={wrap} onChange={e => setWrap(e.target.checked)} /> {t('Wrap lines')}</label>
        {q && <span className="muted-text" role="status">{t('{count} of {total} lines match', { count: format.number(shown.length), total: format.number(lines.length) })}</span>}
      </div>
      {error && <p className="operation-error" role="alert">{error}</p>}
      <pre ref={view} onScroll={e => { const el = e.currentTarget; atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40 }} className={'kube-log' + (wrap ? ' wrap' : '')} tabIndex={0} aria-label={t('Logs of {container}', { container })} aria-busy={text === null}>
        {text === null && !error
          ? t('Loading…')
          : shown.length === 0
            ? <span className="muted-text">{q ? t('No line matches.') : !error && t('The log is empty.')}</span>
            : q ? shown.map((l, i) => <Line key={i} text={l} find={q} />) : text}
      </pre>
    </section>
  )
}

function Line({ text, find }: { text: string; find: string }) {
  if (!find) return <>{text + '\n'}</>
  const at = text.toLowerCase().indexOf(find)
  return <>{text.slice(0, at)}<mark>{text.slice(at, at + find.length)}</mark>{text.slice(at + find.length) + '\n'}</>
}

// ---- a pod's files

type PodListing = { path: string; entries: FileEntry[]; more?: boolean; session: string }
type Sending = { name: string; size: number; sent: number; left: number }

// PodFiles browses a container's files as the machines' file manager does: open a directory, download a
// file, upload files (chosen or dropped, one after another, each with its progress). A container speaks no
// SFTP, so each is a command Beacon runs in it (sh with stat or ls, cat, head), as kubectl cp runs tar
// there: a recorded session in the pod, and each file moved a file transfer. A container without a shell
// cannot be browsed, and the page says so.
function PodFiles({ cluster, namespace, pod, containers: all }: PodProps) {
  const { t, format } = useI18n()
  const containers = all.filter(c => !c.init)
  const container = useQueryParam('container') || containers[0]?.name || ''
  const [typed, setTyped] = useState('') // the path field; path is the directory listed, in which everything is done
  const [listing, setListing] = useState<PodListing | null>(null)
  const path = listing?.path ?? ''
  const here = useRef('') // path, for what ends after the person went on to another directory
  const asked = useRef(0) // the directory asked for last, whose answer counts
  const field = useRef<HTMLInputElement>(null)
  const [error, setError] = useState<{ code: string; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [sending, setSending] = useState<Sending | null>(null)
  const [dropping, setDropping] = useState(false)
  const stop = useRef<AbortController | null>(null)
  const upload = useRef<HTMLInputElement>(null)
  const base = '/kubernetes/clusters/' + enc(cluster) + '/pods/' + enc(namespace) + '/' + enc(pod) + '/files'

  async function load(p: string) {
    const turn = ++asked.current
    const before = field.current?.value
    setBusy(true)
    setError(null)
    try {
      const l = await api.get<PodListing>(base, { query: { container, path: p } })
      if (turn !== asked.current) return
      here.current = l.path
      setListing(l)
      setTyped(now => (now === before ? l.path : now)) // what was typed meanwhile stays
    } catch (err) {
      if (turn === asked.current) setError({ code: err instanceof ApiError ? err.code : '', text: errorText(err) })
    } finally {
      if (turn === asked.current) setBusy(false)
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
      toast(ctl.signal.aborted ? t('Upload cancelled after {count} files', { count: done }) : errorText(err), ctl.signal.aborted ? 'info' : 'danger')
    } finally {
      stop.current = null
      setSending(null)
      await load(here.current)
    }
  }

  const parent = path.replace(/\/[^/]+\/?$/, '') || '/'
  const dragging = (e: DragEvent) => e.dataTransfer.types.includes('Files')
  return (
    <section className={'card file-drop' + (dropping ? ' over' : '')}
      onDragOver={e => { if (!dragging(e) || !listing) return; e.preventDefault(); setDropping(true) }}
      onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropping(false) }}
      onDrop={e => { if (!dragging(e) || !listing) return; e.preventDefault(); setDropping(false); void send([...e.dataTransfer.files]) }}>
      <div className="file-toolbar">
        <ContainerChoice containers={containers} value={container} />
        <form data-free onSubmit={e => { e.preventDefault(); void load(typed) }} className="file-path">
          <button type="button" className="button btn-sm icon-only" aria-label={t('Up')} onClick={() => void load(parent)} disabled={!listing || path === '/'}><Icon name="arrow-up" size="xs" /></button>
          <input ref={field} value={typed} aria-label={t('Path')} spellCheck={false} placeholder={t('The container\'s working directory')} onChange={e => setTyped(e.target.value)} />
          <button type="submit" className="button btn-sm icon-only" aria-label={t('Refresh')} title={t('Refresh')} disabled={busy || !container}><Icon name="refresh-cw" size="xs" /></button>
        </form>
        <button type="button" className="button btn-sm" onClick={() => upload.current?.click()} disabled={!!sending || !listing} title={t('Or drop files here')}><Icon name="upload" size="xs" /><span>{t('Upload')}</span></button>
        <input ref={upload} type="file" multiple hidden onChange={e => { void send([...(e.target.files ?? [])]); e.target.value = '' }} />
      </div>
      {sending && (
        <div className="file-progress" role="status">
          <span className="file-progress-name">{t('Uploading {name}', { name: sending.name })}{sending.left > 0 ? ' · ' + t('{count} more to go', { count: sending.left }) : ''}</span>
          <progress max={sending.size || 1} value={sending.sent} />
          <span className="muted-text">{bytesText(sending.sent)} / {bytesText(sending.size)}</span>
          <button type="button" className="button btn-sm" onClick={() => stop.current?.abort()}>{t('Cancel')}</button>
        </div>
      )}
      {dropping && listing && <p className="file-drop-hint">{t('Drop the files to upload them to {path}', { path: listing.path })}</p>}
      {error && (error.code === 'kube.no_shell'
        ? (
          <div className="check-result bad" role="alert">
            <Icon name="circle-alert" size="xs" />
            <div className="check-result-body">
              <strong>{t('This container cannot be browsed')}</strong>
              <p>{t('It lacks sh, stat or ls, cat or head. Add a debug container with kubectl debug.')}</p>
              <small>{error.text}</small>
            </div>
          </div>
        )
        : <p className="operation-error" role="alert">{error.text}</p>)}
      {(listing || !error) && <table className="mini-table file-table">
        <thead><tr><th>{t('Name')}</th><th>{t('Size')}</th><th className="file-wide">{t('Modified')}</th><th className="file-wide">{t('Permissions')}</th><th /></tr></thead>
        <tbody>
          {(listing?.entries ?? []).map(f => (
            <tr key={f.name}>
              <td>
                {f.type === 'dir'
                  ? <button type="button" className="link-button" onClick={() => void load(join(path, f.name))}><Icon name="folder" size="xs" /> {f.name}</button>
                  : <span title={f.name}><Icon name={f.type === 'link' ? 'external-link' : 'scroll-text'} size="xs" /> {f.name}</span>}
              </td>
              <td>{f.type === 'dir' || !f.mode ? '' : bytesText(f.size)}</td>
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
      </table>}
      {listing?.more && <p className="muted-text">{t('Only the first {count} entries are shown', { count: format.number(10000) })}</p>}
      {listing && <p className="muted-text"><Link href={href('/sessions/' + enc(listing.session))}>{t('The session that read it')}</Link></p>}
    </section>
  )
}

// ---- a shell in a pod

function PodTerminal({ cluster, namespace, pod, containers: all, shown }: PodProps & { shown: boolean }) {
  const { t } = useI18n()
  const me = useMe()
  const containers = all.filter(c => !c.init)
  const wanted = useQueryParam('container') || containers[0]?.name || ''
  const [container, setContainer] = useState(wanted)
  useEffect(() => { if (shown) setContainer(wanted) }, [shown, wanted]) // the logs' choice is not the shell's
  const [command, setCommand] = useState('sh')
  const [running, setRunning] = useState(['sh'])
  const [key, setKey] = useState(0)
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const [session, setSession] = useState('')
  const [prefs] = useTerminalPrefs()
  const statusText: Record<string, string> = { connecting: t('Connecting…'), connected: t('Connected'), closed: t('Closed') }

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

  return (
    <section className="card kube-fill kube-terminal" hidden={!shown}>
      <form className="kube-toolbar" data-free onSubmit={e => { e.preventDefault(); connect() }}>
        <ContainerChoice containers={containers} value={container} />
        <input className="mono-input" value={command} size={14} aria-label={t('Command')} spellCheck={false} onChange={e => setCommand(e.target.value)} />
        <button type="submit" className="button btn-sm"><Icon name="refresh-cw" size="xs" /><span>{t('Reconnect')}</span></button>
        {event.status !== 'error' && <span className={'pill-status ' + (event.status === 'connected' ? 'success' : 'neutral')}>{statusText[event.status]}</span>}
        {event.status === 'closed' && event.exit !== undefined && <span className={'exit ' + (event.exit === 0 ? 'ok' : 'bad')}>{t('exit {code}', { code: event.exit })}</span>}
        {session && <Link href={href('/sessions/' + enc(session))} className="kube-session muted-text">{t('Session')}</Link>}
      </form>
      {event.status === 'error' && event.error && (
        <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{event.error.text}</span></div>
      )}
      <div className="kube-screen">
        {container && (
          <Terminal machine={'cluster:' + cluster} pod={{ cluster, namespace, pod, container, command: running }} csrf={csrf()} connectKey={key}
            fontSize={prefs.font_size || defaultFontSize} fontFamily={prefs.font_family} theme={prefs.theme || 'dark'} copyOnSelect={prefs.copy_on_select}
            label={t('Terminal in pod {pod}', { pod })}
            failedText={t('The shell could not open: it was refused, or the container has no {command}.', { command: running[0] })}
            onEvent={setEvent} />
        )}
      </div>
    </section>
  )
}
