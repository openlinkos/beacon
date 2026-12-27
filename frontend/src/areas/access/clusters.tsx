// Kubernetes clusters: those whose credentials Beacon keeps, which people and agents use through Beacon's proxy
// and never hold the credential of. The list says how each was at its last check and who may use it; a row opens
// the cluster's page (/clusters/NAME) with its objects (cluster.tsx), what it is and how kubectl reaches it, who
// may use it, the sessions in its pods and the requests made to it, from the audit log. Adding, editing and
// importing a kubeconfig are dialogs. One of a cluster's objects opens a page of its own over the cluster's, and so
// does a session in one of its pods.
import { useEffect, useId, useLayoutEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { ApiError, api, apiURL, ensureOK, errorText, useResource } from '../../lib/api'
import { sameDestination } from '../../lib/destination'
import { useI18n } from '../../lib/i18n'
import { openRow, shut } from '../../lib/panels'
import { href, Link, navigate, useQueryParam, workspacePath } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { viaText } from '../../lib/words'
import { listAddress } from '../../navigation'
import {
  Card, ClearFilters, copyText, DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Modal, Moment, NoRecords, ObjectPage, PAGE, PageHeader, Pager, saveFile, SearchRecords, SkeletonRows, Tag, TimeRange, toast,
  useAsked, useConfirm, useDraft, useFilters, useOpen, usePaged, useTimeRange, Who,
} from '../../ui'
import type { Column, Labels } from '../../ui'
import { LinkedItem, useVaultSource, VaultSource } from '../vault/link'
import type { ItemType } from '../vault/shared'
import { AuthorisedNames, AuthorisedUsers, useAuthorised } from './authorised'
import type { Authorised } from './authorised'
import { ClusterObjects, KubeObjectPage } from './cluster'
import type { Chosen } from './cluster'
import { WhoFilter } from './filters'
import { kindOf } from './kube'
import { useClusterChecks } from './last-check'
import type { AuditEntry, LastCheck } from './last-check'
import { GroupPicker } from './machines'
import { SessionPage, SessionTable } from './sessions'
import { enc, labelsOf, labelsText, milliseconds } from './types'
import type { Cluster, ClusterCheck, KubeRequest, MachineGroup } from './types'

type Translate = (text: string, vars?: Record<string, string | number>) => string


// ClustersPage is the list and, over it, the page of the cluster chosen and of one of its objects. view is a tab of
// a pod's page in an older link.
export function ClustersPage({ selected, kind = 'pods', object, view, session }: { selected?: string; kind?: string; object?: Chosen; view?: 'logs' | 'terminal' | 'files'; session?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const manage = useCan('machines:write')
  const writer = manage && me.kind === 'person'
  const browser = useCan('kubernetes:access') && me.kind === 'person' // works in clusters in the console
  const list = useResource<{ clusters: Cluster[] }>('/kubernetes/clusters', { interval: 60_000 })
  const checks = useClusterChecks()
  const authorised = useAuthorised('cluster')
  const [form, toggleForm, closeForm] = useOpen<string>()
  const [changes, setChanges] = useState(0) // an object was changed on its page: the list under it is read again
  const asked = useQueryParam('cluster') // an older link
  useEffect(() => { if (asked && !selected) navigate(href('/clusters/' + enc(asked)) + '?tab=basic', true) }, [asked, selected])
  const podPath = view && object ? href('/clusters/' + enc(selected ?? '') + '/pods/' + enc(object.namespace ?? '') + '/' + enc(object.name)) : ''
  useLayoutEffect(() => {
    if (!podPath) return
    const q = new URLSearchParams(location.search)
    q.set('tab', view!)
    navigate(podPath + '?' + q.toString(), true)
  }, [podPath, view])

  const lastOf = (c: Cluster) => { const x = checks.last.get(c.name); return x && x.at >= c.added ? x : undefined }
  const columns: Column<Cluster>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '24%', value: c => c.name + ' ' + (c.note ?? ''),
      render: c => (
        <span className="marked-name">
          <Mark icon="container" size="sm" quiet />
          <span className="machine-name">
            <span className="machine-title"><strong title={c.name}>{c.name}</strong>{c.critical && <Tag name={t('Core')} />}</span>
            {c.note && <small title={c.note}>{c.note}</small>}
          </span>
        </span>
      ),
    },
    {
      key: 'state', header: t('Last check'), width: '170px', value: c => lastOf(c)?.status ?? '',
      render: c => <CheckState cluster={c} last={lastOf(c)} when />,
    },
    { key: 'version', header: t('Version'), width: '110px', value: c => lastOf(c)?.version, render: c => lastOf(c)?.version ?? <span className="muted-text">–</span> },
    { key: 'server', header: t('API server'), value: c => c.server, render: c => <code className="mono-text cell-clip" title={c.server}>{c.server}</code> },
    ...(authorised ? [{ key: 'users', header: t('Authorised users'), width: '20%', phone: false, value: c => authorised(c).map(a => a.subject.name ?? '').join(' '), render: c => <AuthorisedNames of={authorised(c)} /> } as Column<Cluster>] : []),
    { key: 'labels', header: t('Labels'), phone: false, value: c => labelsText(c.labels), render: c => <span className="tag-list">{Object.entries(c.labels ?? {}).map(([k, v]) => <Tag key={k} name={k} value={v} />)}</span> },
  ]

  const cluster = list.data?.clusters.find(c => c.name === selected)
  const usable = !!cluster?.use && browser
  const shown = kindOf(kind)
  // An event is a record of the list, not an object with a page of its own: a link to one unfolds it there.
  const page = usable && shown && shown.id !== 'events' ? object : undefined
  const added = async (c: Cluster) => {
    await list.reload()
    closeForm()
    openRow('open', () => navigate(href('/clusters/' + enc(c.name)) + '?tab=basic'))
  }
  const add = writer && <button type="button" className="button primary" aria-expanded={form === 'add'} onClick={() => toggleForm('add')}><Icon name="plus" size="xs" /><span>{t('Add cluster')}</span></button>
  return (
    <div className="page-stack">
      <PageHeader title={t('Kubernetes clusters')}
        actions={writer && <>
          {add}
          <button type="button" className="button" aria-expanded={form === 'import'} onClick={() => toggleForm('import')}><Icon name="upload" size="xs" /><span>{t('Import kubeconfig')}</span></button>
        </>} />
      <DataTable label={t('Kubernetes clusters')} rows={list.data?.clusters?.filter(c => manage || c.use)} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={c => c.name} urlState searchPlaceholder={t('Search clusters')} onRowClick={c => navigate(href('/clusters/' + enc(c.name)))} activeKey={selected}
        empty={<EmptyState icon="container" title={t('No clusters')} action={add} />} />
      {selected && (
        <ClusterPage key={selected} name={selected} at={workspacePath(session ? listAddress()?.pathname ?? '' : location.pathname) ?? undefined} cluster={cluster} missing={!!list.data && !cluster} usable={usable} writer={writer}
          kind={kind} event={shown?.id === 'events' ? object : undefined} changes={changes} last={cluster && lastOf(cluster)} authorised={cluster && authorised?.(cluster)}
          onClose={() => navigate(href('/clusters'))} onChanged={async () => { await list.reload() }} onChecked={checks.reload} />
      )}
      {page && shown && <KubeObjectPage key={[selected, shown.id, page.namespace, page.name].join('/')} cluster={selected!} kind={shown} object={page} onChanged={() => setChanges(n => n + 1)} />}
      {selected && session && <SessionPage key={session} id={session} back={selected} onClose={() => navigate(listAddress()?.pathname ?? href('/clusters/' + enc(selected)) + '?tab=sessions')} />}
      {form === 'add' && <ClusterForm onClose={closeForm} onSaved={added} />}
      {form === 'import' && <ImportKubeconfig onClose={closeForm} onSaved={added} />}
    </div>
  )
}

function credentialText(t: Translate, c: Cluster): string {
  return !c.credential.set ? t('Not set') : c.credential.kind === 'client_certificate' ? t('Client certificate') : t('Token')
}

// checkWord is a check's outcome in a word or two.
function checkWord(t: Translate, status: string): string {
  return status === 'ready' ? t('Ready') : status === 'refused' ? t('Credential refused') : t('Unreachable')
}

function CheckState({ cluster, last, when }: { cluster: Cluster; last?: LastCheck; when?: boolean }) {
  const { t, format } = useI18n()
  if (!cluster.credential.set) return <span className="pill-status danger">{t('No credential')}</span>
  if (!last) return <span className="muted-text">{t('Not checked')}</span>
  return (
    <span className="last-check">
      <span className={'pill-status ' + (last.status === 'ready' ? 'success' : 'danger')} title={last.problem ?? format.dateTime(last.at)}>{checkWord(t, last.status)}</span>
      {when && <small>{format.relative(last.at)}</small>}
    </span>
  )
}

// ---- a cluster's page

function ClusterPage({ name, at, cluster: c, missing, usable, writer, kind, event, changes, last, authorised, onClose, onChanged, onChecked }: {
  name: string
  at?: string // its path, which one of its parts may follow
  cluster?: Cluster
  missing: boolean
  usable: boolean
  writer: boolean
  kind: string
  event?: Chosen
  changes: number
  last?: LastCheck
  authorised?: Authorised[]
  onClose: () => void
  onChanged: () => Promise<void>
  onChecked: () => Promise<void>
}) {
  const { t, format } = useI18n()
  const [form, toggleForm, closeForm] = useOpen<string>()
  const [checking, setChecking] = useState(false)
  const [found, setFound] = useState<ClusterCheck | null>(null) // the check made here
  const [confirm, confirmDialog] = useConfirm()
  const log = useCan('status:read')
  const records = useCan('sessions:read|machines:ssh')
  if (missing) {
    return <ObjectPage title={name} onClose={onClose}><EmptyState icon="search" title={t('No cluster called {name}', { name })} /></ObjectPage>
  }
  const path = '/kubernetes/clusters/' + enc(name)

  async function check() {
    setChecking(true)
    try {
      const r = await api.post<ClusterCheck>(path + '/check')
      setFound(r)
      if (r.authenticated) toast(t('Reachable and authenticated: {version}', { version: r.version || '?' }))
      await onChecked()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setChecking(false)
    }
  }
  const remove = () => confirm({
    title: t('Remove the cluster {name}?', { name }),
    consequence: t('Its credential is deleted and its open sessions close at once.'),
    confirmLabel: t('Remove cluster'),
    run: async () => {
      await api.del(path)
      toast(t('Cluster {name} removed', { name }))
      await onChanged()
      onClose()
    },
  })

  const state = found
    ? { status: found.authenticated ? 'ready' : found.reachable ? 'refused' : 'unreachable', at: last?.at ?? new Date().toISOString(), version: found.version, problem: found.problem }
    : last
  return (
    <ObjectPage title={name} at={at} mark={<Mark icon="container" size="lg" />} onClose={onClose}
      status={c && <>{c.critical && <span title={t('Core: only an owner changes it')}><Tag name={t('Core')} /></span>}<CheckState cluster={c} last={state} /></>}
      meta={c && (c.note || state?.version) && <>{c.note && <span>{c.note}</span>}{state?.version && <span>{state.version}</span>}</>}
      menu={writer && c ? [{ label: t('Remove'), icon: 'trash', danger: true, onSelect: remove }] : undefined}
      actions={c && <>
        <button type="button" className="button" disabled={checking} onClick={() => void check()}><Icon name="shield-check" size="xs" /><span>{checking ? t('Checking…') : t('Check connection')}</span></button>
        {writer && <button type="button" className="button" aria-expanded={form === 'edit'} onClick={() => toggleForm('edit')}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
      </>}
      tabs={c && [
        { key: 'objects', label: t('Objects'), hidden: !usable, render: () => <ClusterObjects cluster={name} kind={kind} event={event} changes={changes} /> },
        { key: 'basic', label: t('Basic'), render: () => <Basic cluster={c} signedIn={found?.user} /> },
        { key: 'users', label: t('Authorised users'), count: authorised?.length, hidden: !authorised, render: () => <AuthorisedUsers of={authorised!} /> },
        { key: 'sessions', label: t('Sessions'), hidden: !records, render: () => <SessionTable machine={'cluster:' + name} from={'/clusters/' + enc(name)} /> },
        { key: 'requests', label: t('Requests'), hidden: !log, render: () => <Requests cluster={name} /> },
      ]}>
      {!c && <SkeletonRows rows={4} />}
      {state && state.status !== 'ready' && (
        <div className="check-result bad" role="status">
          <Icon name="circle-alert" size="xs" />
          <div className="check-result-body">
            <strong>{state.status === 'refused' ? t('Reachable, but the cluster does not take the credential') : t('Not reachable')}</strong>
            {state.problem && <code className="check-problem">{state.problem}</code>}
            <small>{format.dateTime(state.at)}</small>
          </div>
        </div>
      )}
      {form === 'edit' && c && <ClusterForm cluster={c} onClose={closeForm} onSaved={async () => { await onChanged(); closeForm() }} />}
      {confirmDialog}
    </ObjectPage>
  )
}

function Basic({ cluster: c, signedIn }: { cluster: Cluster; signedIn?: string }) {
  const { t, format } = useI18n()
  const groups = useResource<{ groups: MachineGroup[] }>(c.groups?.length ? '/machine-groups' : null)
  const labels = Object.entries(c.labels ?? {})
  return (
    <>
      <Card>
        <dl className="facts">
          <div><dt>{t('API server')}</dt><dd className="fact-mono">{c.server}</dd></div>
          <div><dt>{t('Credential')}</dt><dd>{credentialText(t, c)}</dd></div>
          {c.link && <div><dt>{t('Vault item')}</dt><dd><LinkedItem link={c.link} /></dd></div>}
          {c.link?.pushed_at && <div><dt>{t('Value updated')}</dt><dd>{format.dateTime(c.link.pushed_at)}</dd></div>}
          <div><dt>{t('TLS')}</dt><dd>{c.insecure_skip_tls_verify ? t('TLS, certificate not checked') : t('TLS, certificate checked')}</dd></div>
          <div><dt>{t('Impersonation')}</dt><dd>{c.impersonate ? t('Yes') : t('No')}</dd></div>
          {signedIn && <div><dt>{t('Signed in as')}</dt><dd className="fact-mono">{signedIn}</dd></div>}
          {!!c.groups?.length && <div><dt>{t('Machine groups')}</dt><dd className="tag-list">{c.groups.map(g => <Tag key={g} name={groups.data?.groups.find(x => x.id === g)?.path ?? g} />)}</dd></div>}
          {labels.length > 0 && <div><dt>{t('Labels')}</dt><dd className="tag-list">{labels.map(([k, v]) => <Tag key={k} name={k} value={v} />)}</dd></div>}
          <div><dt>{t('Added')}</dt><dd>{format.dateTime(c.added)}</dd></div>
          {c.added_by && <div><dt>{t('Creator')}</dt><dd><Who name={c.added_by} /></dd></div>}
          {c.updated && c.version > 1 && <div><dt>{t('Updated')}</dt><dd>{format.dateTime(c.updated)}</dd></div>}
        </dl>
      </Card>
      {c.url && <ForKubectl cluster={c} />}
    </>
  )
}

// ForKubectl is where kubectl reaches the cluster through Beacon, and a kubeconfig for it with a credential of the
// person's own; the API asks for their password again when they signed in long ago.
function ForKubectl({ cluster: c }: { cluster: Cluster }) {
  const { t } = useI18n()
  const id = useId()
  const me = useMe()
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [refused, setRefused] = useState('') // the password or the code
  const [busy, setBusy] = useState(false)
  const close = () => { setConfirming(false); setPassword(''); setCode(''); setRefused('') }
  async function download(e?: FormEvent) {
    e?.preventDefault()
    setBusy(true)
    setRefused('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
        close()
      }
      const resp = await fetch(apiURL('/kubernetes/clusters/' + enc(c.name) + '/kubeconfig'), { credentials: 'same-origin', headers: { Accept: 'application/yaml' } })
      await ensureOK(resp)
      saveFile(await resp.blob(), 'beacon-' + c.name + '.kubeconfig')
      toast(t('Kubeconfig downloaded, valid for 12 hours'))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else if (confirming) setRefused(errorText(err))
      else toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Card title={t('Server for kubectl')} actions={<>
      <button type="button" className="button btn-sm" onClick={() => void copyText(c.url!, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
      {c.use && me.kind === 'person' && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void download()}><Icon name="download" size="xs" /><span>{t('Download kubeconfig')}</span></button>}
    </>}>
      <pre className="mono-block">{c.url}</pre>
      <p className="muted-text">{t('Exec and attach need kubectl 1.30 or later.')}</p>
      <Modal open={confirming} title={t('Download kubeconfig')} onClose={close}
        footer={<>
          <button type="button" className="button" onClick={close} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form={id} className="button primary" disabled={busy || !password}>{t('Download')}</button>
        </>}>
        <form id={id} className="ws-form" data-free onSubmit={download}>
          <Field label={t('Password')} htmlFor={id + '-password'}><input id={id + '-password'} type="password" autoComplete="current-password" value={password} autoFocus onChange={e => setPassword(e.target.value)} /></Field>
          <Field label={t('Code')} htmlFor={id + '-code'} help={t('If you sign in with a second step.')}><input id={id + '-code'} inputMode="numeric" autoComplete="one-time-code" value={code} onChange={e => setCode(e.target.value)} /></Field>
          {refused && <p className="operation-error" role="alert">{refused}</p>}
        </form>
      </Modal>
    </Card>
  )
}

// ---- the requests made to a cluster, by kubectl and in the console

function requestTone(k: KubeRequest): string {
  if (k.refused || k.error || k.status >= 500) return 'danger'
  return k.status >= 400 ? 'warning' : 'success'
}

function requestObject(k: KubeRequest): string {
  if (!k.resource) return k.path ?? ''
  const what = k.resource + (k.subresource ? '/' + k.subresource : '')
  const where = [k.namespace, k.name].filter(Boolean).join('/')
  return where ? what + ' ' + where : what
}

function Requests({ cluster }: { cluster: string }) {
  const { t, format } = useI18n()
  const { q, ...asked } = useAsked('q', 'person', 'actor')
  const log = usePaged<{ entries: AuditEntry[] }>('/audit', { action: 'kube_request', target: 'cluster:' + cluster, q, ...asked, ...useTimeRange() }, 30_000)
  const { count, narrowed, clear } = useFilters(['range', 'from', 'to', 'person', 'actor'])
  const columns: Column<AuditEntry>[] = [
    { key: 'request', header: t('Request'), primary: true, className: 'record-cell', render: e => e.kube
      ? <span className="record-text"><Tag name={e.kube.verb} /><code title={requestObject(e.kube)}>{requestObject(e.kube)}</code></span>
      : <span className="record-text"><code>{e.detail}</code></span> },
    { key: 'actor', header: t('Done by'), render: e => <Who name={e.actor} /> },
    { key: 'status', header: t('Status'), render: e => e.kube && <span className={'pill-status ' + requestTone(e.kube)}>{e.kube.refused ? t('Refused') : e.kube.status || t('Failed')}</span> },
    { key: 'time', header: t('Time'), render: e => <Moment at={e.time} /> },
    { key: 'duration', header: t('Duration'), align: 'end', phone: false, render: e => e.kube && milliseconds(format.number, e.kube.duration_ms) },
  ]
  return (
    <DataTable label={t('Requests')} rows={log.data?.entries} loading={log.loading} error={log.error && errorText(log.error)} columns={columns.map(c => ({ ...c, sortable: false }))} rowKey={e => String(e.seq)} pageSize={0}
      search={<SearchRecords label={t('Search requests')} />} filterRow={count}
      filters={<>
        <TimeRange />
        <WhoFilter />
        <ClearFilters count={count} onClear={clear} />
      </>}
      expand={e => <RequestDetail e={e} />}
      footer={(log.total > PAGE || log.page > 1) && <Pager page={log.page} total={log.total} />}
      empty={<NoRecords icon="scroll-text" what={t('No requests in this time')} narrowed={narrowed} onClear={clear} />} />
  )
}

function RequestDetail({ e }: { e: AuditEntry }) {
  const { t } = useI18n()
  const k = e.kube
  if (!k) return <pre className="mono-block">{e.detail}</pre>
  return (
    <>
      <pre className="mono-block">{k.method} {k.path}</pre>
      <dl className="facts-line">
        <div><dt>{t('Through')}</dt><dd>{viaText(t, e.via)}</dd></div>
        {k.user_agent && !k.user_agent.startsWith('Mozilla/') && <div><dt>{t('Client')}</dt><dd>{k.user_agent.split(' ')[0]}</dd></div>}
        {k.run && <div><dt>{t('Agent run')}</dt><dd>{k.run}</dd></div>}
        {k.reason && <div><dt>{t('Reason')}</dt><dd>{k.reason}</dd></div>}
        {k.session && <div className="facts-end"><Link className="button btn-sm" href={href('/sessions/' + enc(k.session))}><Icon name="history" size="xs" /><span>{t('Session')}</span></Link></div>}
      </dl>
      {(k.refused || k.error) && <p className="operation-error">{k.error || k.refused}</p>}
      {k.body !== undefined ? <pre className="mono-block">{JSON.stringify(k.body, null, 2)}</pre> : k.body_omitted && <p className="muted-text">{k.body_omitted}</p>}
    </>
  )
}

// ---- adding and editing

type Common = { impersonate: boolean; labels: string; groups: string[]; critical: boolean; note: string }
const commonOf = (c?: Cluster): Common => ({ impersonate: c?.impersonate ?? false, labels: labelsText(c?.labels), groups: c?.groups ?? [], critical: c?.critical ?? false, note: c?.note ?? '' })
const commonBody = (v: Partial<Common>) => ({ impersonate: v.impersonate, labels: v.labels === undefined ? undefined : labelsOf(v.labels), groups: v.groups, note: v.note })

// CommonFields are what a cluster has however its credential came: its place, its labels and what it is.
function CommonFields({ id, value: v, onChange }: { id: string; value: Common; onChange: (v: Common) => void }) {
  const { t } = useI18n()
  const me = useMe()
  const owner = useCan('accounts:write') && me.kind === 'person'
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  return (
    <>
      <div className="field-pair">
        <Field label={t('Machine groups')}>
          {groups.data?.groups.length === 0
            ? <p className="muted-text">{t('No machine groups')}</p>
            : <GroupPicker groups={groups.data?.groups ?? []} value={v.groups} onChange={picked => onChange({ ...v, groups: picked })} />}
        </Field>
        <Field label={t('Labels')} htmlFor={id + '-labels'}><input id={id + '-labels'} value={v.labels} spellCheck={false} placeholder="env=prod, region=eu" onChange={e => onChange({ ...v, labels: e.target.value })} /></Field>
      </div>
      <Field label={t('Note')} htmlFor={id + '-note'}><input id={id + '-note'} value={v.note} maxLength={500} onChange={e => onChange({ ...v, note: e.target.value })} /></Field>
      <label className="check-line"><input type="checkbox" checked={v.impersonate} onChange={e => onChange({ ...v, impersonate: e.target.checked })} /> {t('Impersonate whoever acts, for the cluster\'s RBAC')}</label>
      {owner && <label className="check-line"><input type="checkbox" checked={v.critical} onChange={e => onChange({ ...v, critical: e.target.checked })} /> {t('Core: only an owner changes it')}</label>}
    </>
  )
}

type CredentialKind = 'keep' | 'token' | 'client_certificate'

// The items a cluster's certificate and key may be fields of.
const withFields: ItemType[] = ['api', 'login', 'ssh_key', 'note']

// ClusterForm adds a cluster by its API server and a credential for it, or changes one, whose credential stays
// unless another is given: what is kept is never shown. A credential is typed, or comes from a vault item.
function ClusterForm({ cluster, onClose, onSaved }: { cluster?: Cluster; onClose: () => void; onSaved: (c: Cluster) => Promise<void> }) {
  const { t } = useI18n()
  const id = useId()
  const [name, setName] = useState('')
  const [picked, setKind] = useState<CredentialKind>(cluster ? 'keep' : 'token')
  const [token, setToken] = useState('')
  const [cert, setCert] = useState('')
  const [key, setKey] = useState('')
  const wants = [{ to: 'client_certificate', label: t('Client certificate') }, { to: 'client_key', label: t('Its key') }]
  const tokenFrom = useVaultSource(undefined, undefined, cluster?.server)
  const certFrom = useVaultSource(undefined, wants, cluster?.server)
  const draft = useDraft({ server: cluster?.server ?? '', ca: cluster?.ca ?? '', insecure: cluster?.insecure_skip_tls_verify ?? false, ...commonOf(cluster) }, cluster?.version,
    !!(token || cert || key || tokenFrom.choice.item || certFrom.choice.item))
  const { value: v, own, set } = draft
  const groups = useResource<{ groups: MachineGroup[] }>(draft.theirs?.to.groups ? '/machine-groups' : null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // A kept token goes only to the server it was given for, checked as it was; a certificate's key is never sent.
  const moved = !!cluster && cluster.credential.set && cluster.credential.kind !== 'client_certificate'
    && (('server' in own && !sameDestination(cluster.server, v.server)) || (!cluster.insecure_skip_tls_verify && (v.insecure || ('ca' in own && v.ca.trim() !== (cluster.ca ?? '')))))
  const kind = moved && picked === 'keep' ? 'token' : picked
  const from = kind === 'token' ? tokenFrom : kind === 'client_certificate' ? certFrom : undefined
  // A link holds for the server it was made for, checked as it was.
  const unlinks = !!cluster?.link && kind === 'keep'
    && (('server' in own && v.server.trim() !== cluster.server) || v.insecure !== !!cluster.insecure_skip_tls_verify || ('ca' in own && v.ca.trim() !== (cluster.ca ?? '')))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = ({ ca, insecure, ...f }: Partial<typeof v>) => ({
      ...commonBody(f), critical: f.critical, server: f.server,
      ...((ca !== undefined || insecure !== undefined) && { ca: v.insecure ? '' : v.ca, insecure_skip_tls_verify: v.insecure }),
      ...(from && !from.typed ? from.body : kind === 'token' ? { token } : kind === 'client_certificate' ? { client_certificate: cert, client_key: key } : {}),
    })
    try {
      const saved = await draft.save((own, version) => cluster
        ? api.patch<Cluster>('/kubernetes/clusters/' + enc(cluster.name), { ...body(own), if_version: version })
        : api.post<Cluster>('/kubernetes/clusters', { name, ...body(v) }))
      toast(cluster ? t('Cluster {name} saved', { name: saved.name }) : t('Cluster {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const choice = (value: CredentialKind, text: string) => <label><input type="radio" name="cl-kind" checked={kind === value} onChange={() => setKind(value)} /> {text}</label>
  const words: Labels<typeof v> = {
    server: t('API server'), ca: t('CA bundle'), insecure: t('Check no certificate (insecure)'), impersonate: t('Impersonate whoever acts, for the cluster\'s RBAC'), labels: t('Labels'),
    groups: [t('Machine groups'), ids => ids.map(id => groups.data?.groups.find(g => g.id === id)?.path ?? id).join(t(', '))], critical: t('Core'), note: t('Note'),
  }
  return (
    <Dialog wide title={cluster ? t('Edit {name}', { name: cluster.name }) : t('Add cluster')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form={id} className="button primary" disabled={busy || !v.server.trim() || (!cluster && !name.trim()) || (!!from && !from.ready)}>{cluster ? t('Save') : t('Add cluster')}</button>
      </>}>
      <form id={id} className="ws-form" onSubmit={save}>
        <div className="field-pair">
          {!cluster && <Field label={t('Name')} htmlFor={id + '-name'}><input id={id + '-name'} value={name} maxLength={63} spellCheck={false} placeholder="prod" onChange={e => setName(e.target.value)} /></Field>}
          <Field label={t('API server')} htmlFor={id + '-server'}><input id={id + '-server'} value={v.server} spellCheck={false} placeholder="https://k8s.example.com:6443" onChange={e => set({ server: e.target.value })} /></Field>
        </div>
        <Field label={t('CA bundle')} htmlFor={id + '-ca'} help={t('PEM. Empty: the system\'s roots.')}>
          <textarea id={id + '-ca'} className="mono-textarea" rows={3} value={v.ca} spellCheck={false} disabled={v.insecure} placeholder="-----BEGIN CERTIFICATE-----" onChange={e => set({ ca: e.target.value })} />
        </Field>
        <label className="check-line"><input type="checkbox" checked={v.insecure} onChange={e => set({ insecure: e.target.checked })} /> {t('Check no certificate (insecure)')}</label>
        <Field label={t('Credential')} help={moved ? t('The destination changed. Give its secrets again.') : unlinks ? t('Saving ends the link to the vault item.') : from?.typed ? t('It is not shown again after saving.') : undefined}>
          <div className="segmented-choice" role="radiogroup" aria-label={t('Credential')}>
            {cluster && !moved && choice('keep', t('Keep the one set'))}
            {choice('token', t('Token'))}
            {choice('client_certificate', t('Client certificate'))}
          </div>
        </Field>
        {kind === 'keep' && cluster?.link && <LinkedItem link={cluster.link} />}
        {kind === 'token' && <VaultSource from={tokenFrom} id={id + '-token'} types={['api']}>
          <Field label={t('Token')} htmlFor={id + '-token'}><textarea id={id + '-token'} className="mono-textarea" rows={3} required={moved} value={token} spellCheck={false} autoComplete="off" onChange={e => setToken(e.target.value)} /></Field>
        </VaultSource>}
        {kind === 'client_certificate' && <VaultSource from={certFrom} id={id + '-pair'} types={withFields} wants={wants}>
          <div className="field-pair">
            <Field label={t('Client certificate')} htmlFor={id + '-cert'}><textarea id={id + '-cert'} className="mono-textarea" rows={4} required={moved} value={cert} spellCheck={false} onChange={e => setCert(e.target.value)} /></Field>
            <Field label={t('Its key')} htmlFor={id + '-key'}><textarea id={id + '-key'} className="mono-textarea" rows={4} required={moved} value={key} spellCheck={false} autoComplete="off" onChange={e => setKey(e.target.value)} /></Field>
          </div>
        </VaultSource>}
        <CommonFields id={id} value={v} onChange={set} />
        <FormProblem draft={draft} labels={words} error={error} />
      </form>
    </Dialog>
  )
}

// ImportKubeconfig adds the cluster of a kubeconfig, pasted or read from its file, with the credential in it.
function ImportKubeconfig({ onClose, onSaved }: { onClose: () => void; onSaved: (c: Cluster) => Promise<void> }) {
  const { t } = useI18n()
  const id = useId()
  const [name, setName] = useState('')
  const [text, setText] = useState('')
  const [context, setContext] = useState('')
  const [common, setCommon] = useState(() => commonOf())
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const saved = await api.post<Cluster>('/kubernetes/clusters', { name, kubeconfig: text, context, ...commonBody(common), critical: common.critical })
      toast(t('Cluster {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog wide title={t('Import kubeconfig')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form={id} className="button primary" disabled={busy || !name.trim() || !text.trim()}>{t('Import')}</button>
      </>}>
      <form id={id} className="ws-form" onSubmit={save}>
        <div className="field-pair">
          <Field label={t('Name')} htmlFor={id + '-name'}><input id={id + '-name'} value={name} maxLength={63} spellCheck={false} placeholder="prod" onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Context')} htmlFor={id + '-context'} help={t('Empty: its current context.')}><input id={id + '-context'} value={context} spellCheck={false} onChange={e => setContext(e.target.value)} /></Field>
        </div>
        <Field label={t('Kubeconfig')} htmlFor={id + '-text'} help={t('Files embedded, no exec plugin, as kubectl config view --raw --flatten --minify writes')}>
          <textarea id={id + '-text'} className="mono-textarea" rows={8} value={text} spellCheck={false} onChange={e => setText(e.target.value)} />
        </Field>
        <CommonFields id={id} value={common} onChange={setCommon} />
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}
