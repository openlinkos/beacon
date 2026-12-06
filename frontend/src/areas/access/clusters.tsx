// Kubernetes clusters: those whose credentials Beacon keeps, which people and agents use with kubectl
// through Beacon's proxy (https://BEACON/k8s/NAME) and never hold the cluster's credential. A table
// page; a row opens the cluster's drawer (?cluster=NAME): its form (the credential write-only), Check, a
// kubeconfig to download and its latest requests from the audit log. Sessions in pods are in Sessions.
// A cluster the person may use opens on pages of its own (cluster.tsx), to work in it in the browser.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { ApiError, api, apiURL, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { can, useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { enc } from './types'
import type { Cluster, ClusterCheck, KubeRequest, MachineGroup } from './types'

type AuditEntry = { time: string; actor: string; via: string; action: string; target?: string; detail?: string; kube?: KubeRequest }

// labelsText writes labels as k=v, comma-separated, and labelsOf reads them back.
const labelsText = (l?: Record<string, string>) => Object.entries(l ?? {}).map(([k, v]) => k + '=' + v).join(', ')
function labelsOf(s: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of s.split(',')) {
    const [k, v] = part.split('=')
    if (k?.trim() && v?.trim()) out[k.trim()] = v.trim()
  }
  return out
}

export function ClustersPage() {
  const { t } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const browser = useCan('kubernetes:access') && me.kind === 'person' // works in clusters in the console
  const list = useResource<{ clusters: Cluster[] }>('/kubernetes/clusters', { interval: 60_000 })
  const open = useQueryParam('cluster')
  const [adding, setAdding] = useState(false)
  const selected = list.data?.clusters.find(c => c.name === open)

  const columns: Column<Cluster>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '22%', value: c => c.name + ' ' + (c.note ?? ''),
      render: c => (
        <span className="machine-name">
          <span className="machine-title"><strong title={c.name}>{c.name}</strong>{c.critical && <span className="pill-status warning">{t('Core')}</span>}</span>
          {c.note && <small title={c.note}>{c.note}</small>}
        </span>
      ),
    },
    { key: 'server', header: t('API server'), value: c => c.server, render: c => <code className="mono-text cell-clip" title={c.server}>{c.server}</code> },
    {
      key: 'credential', header: t('Credential'), width: '150px', value: c => c.credential.kind ?? '',
      render: c => <span className={'pill-status ' + (c.credential.set ? 'success' : 'danger')}>{c.credential.set ? credentialText(t, c.credential.kind) : t('Not set')}</span>,
    },
    { key: 'labels', header: t('Labels'), phone: false, value: c => labelsText(c.labels), render: c => <span className="tag-list">{Object.entries(c.labels ?? {}).map(([k, v]) => <Tag key={k} name={k} value={v} />)}</span> },
    { key: 'use', header: t('You may use it'), width: '120px', value: c => (c.use ? 'yes' : 'no'), render: c => <span className={'pill-status ' + (c.use ? 'success' : 'neutral')}>{c.use ? t('Yes') : t('No')}</span> },
    ...(browser ? [{
      key: 'open', header: '', width: '90px', sortable: false, searchable: false, phone: false,
      render: (c: Cluster) => c.use && <a className="button btn-sm" href={href('/clusters/' + enc(c.name) + '/pods')}><Icon name="arrow-up-right" size="xs" /><span>{t('Open')}</span></a>,
    }] : []),
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Kubernetes clusters')}
        subtitle={t('Beacon keeps each cluster\'s credential. People and agents use a cluster with kubectl through Beacon, with their own Beacon credential, and every request, exec and port-forward is recorded.')}
        actions={writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add cluster')}</span></button>} />
      <DataTable label={t('Kubernetes clusters')} rows={list.data?.clusters} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={c => c.name} urlState searchPlaceholder={t('Search clusters')} onRowClick={c => setQuery({ cluster: c.name })} activeKey={open}
        empty={<EmptyState icon="container" title={t('No clusters')}>{t('Add a cluster with its API server and a credential (a ServiceAccount\'s token, say). An access rule that selects it then lets people and agents use it.')}</EmptyState>} />
      {(adding || selected) && (
        <ClusterDrawer key={selected?.name ?? 'new'} cluster={adding ? undefined : selected} editable={writer}
          onClose={() => { setAdding(false); setQuery({ cluster: null }) }}
          onSaved={async c => { setAdding(false); await list.reload(); setQuery({ cluster: c?.name ?? null }) }} />
      )}
    </div>
  )
}

function credentialText(t: (s: string) => string, kind?: string): string {
  return kind === 'client_certificate' ? t('Client certificate') : t('Token')
}

type CredentialKind = 'keep' | 'token' | 'client_certificate' | 'kubeconfig'

function ClusterDrawer({ cluster, editable, onClose, onSaved }: { cluster?: Cluster; editable: boolean; onClose: () => void; onSaved: (c?: Cluster) => void | Promise<void> }) {
  const { t, format } = useI18n()
  const me = useMe()
  const owner = useCan('accounts:write') && me.kind === 'person'
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const reader = useCan('status:read')
  const requests = useResource<{ entries: AuditEntry[] }>(cluster && reader ? '/audit' : null,
    { query: { target: 'cluster:' + (cluster?.name ?? ''), limit: 20 }, interval: 30_000 })
  const [name, setName] = useState(cluster?.name ?? '')
  const [server, setServer] = useState(cluster?.server ?? '')
  const [ca, setCA] = useState(cluster?.ca ?? '')
  const [insecure, setInsecure] = useState(cluster?.insecure_skip_tls_verify ?? false)
  const [kind, setKind] = useState<CredentialKind>(cluster ? 'keep' : 'token')
  const [token, setToken] = useState('')
  const [cert, setCert] = useState('')
  const [key, setKey] = useState('')
  const [kubeconfig, setKubeconfig] = useState('')
  const [context, setContext] = useState('')
  const [impersonate, setImpersonate] = useState(cluster?.impersonate ?? false)
  const [labels, setLabels] = useState(labelsText(cluster?.labels))
  const [picked, setPicked] = useState<string[]>(cluster?.groups ?? [])
  const [critical, setCritical] = useState(cluster?.critical ?? false)
  const [note, setNote] = useState(cluster?.note ?? '')
  const [check, setCheck] = useState<ClusterCheck | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const credential = kind === 'token' ? { token } : kind === 'client_certificate' ? { client_certificate: cert, client_key: key } : {}
    try {
      let saved: Cluster
      if (cluster) {
        saved = await api.patch<Cluster>('/kubernetes/clusters/' + enc(cluster.name), {
          server, ca: insecure ? '' : ca, insecure_skip_tls_verify: insecure, impersonate, labels: labelsOf(labels), groups: picked, note,
          ...(critical !== !!cluster.critical ? { critical } : {}), ...credential, if_version: cluster.version,
        })
      } else {
        saved = await api.post<Cluster>('/kubernetes/clusters', kind === 'kubeconfig'
          ? { name, kubeconfig, context, impersonate, labels: labelsOf(labels), groups: picked, critical, note }
          : { name, server, ca: insecure ? '' : ca, insecure_skip_tls_verify: insecure, impersonate, labels: labelsOf(labels), groups: picked, critical, note, ...credential })
      }
      toast(cluster ? t('Cluster {name} saved', { name: saved.name }) : t('Cluster {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  async function runCheck() {
    if (!cluster) return
    setBusy(true)
    try {
      setCheck(await api.post<ClusterCheck>('/kubernetes/clusters/' + enc(cluster.name) + '/check'))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  // download fetches a kubeconfig with a credential of the person's own for kubectl in it, asking for
  // their password again when the API wants a recent sign-in.
  async function download(e?: FormEvent) {
    e?.preventDefault()
    if (!cluster) return
    setBusy(true)
    setError('')
    try {
      if (confirming) {
        await api.post('/sign-in/confirm', { password, code: code.trim() })
        setConfirming(false); setPassword(''); setCode('')
      }
      const resp = await fetch(apiURL('/kubernetes/clusters/' + enc(cluster.name) + '/kubeconfig'), { credentials: 'same-origin', headers: { Accept: 'application/yaml' } })
      if (!resp.ok) {
        const data: { code?: string; error?: string } = await resp.json().catch(() => ({}))
        throw new ApiError(resp.status, data.code ?? '', data.error ?? resp.statusText)
      }
      const url = URL.createObjectURL(await resp.blob())
      const a = document.createElement('a')
      a.href = url
      a.download = 'beacon-' + cluster.name + '.kubeconfig'
      a.click()
      URL.revokeObjectURL(url)
      toast(t('Kubeconfig downloaded: it holds a credential of yours for this cluster, valid for 12 hours'))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'auth.recent_sign_in') setConfirming(true)
      else setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  function remove() {
    if (!cluster) return
    confirm({
      title: t('Remove the cluster {name}?', { name: cluster.name }),
      consequence: t('Beacon forgets its credential, and what is open on it closes at once. What was done on it stays on record.'),
      confirmLabel: t('Remove cluster'),
      run: async () => { await api.del('/kubernetes/clusters/' + enc(cluster.name)); toast(t('Cluster {name} removed', { name: cluster.name })); await onSaved(undefined) },
    })
  }

  return (
    <Drawer open wide title={cluster ? cluster.name : t('Add cluster')}
      subtitle={cluster ? t('Version {version}, updated {when}', { version: cluster.version, when: format.dateTime(cluster.updated || cluster.added) }) : undefined} onClose={onClose}
      footer={<>
        {cluster && editable && <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove cluster')}</span></button>}
        {cluster && <button type="button" className="button" onClick={() => void runCheck()} disabled={busy}><Icon name="activity" size="xs" /><span>{t('Check')}</span></button>}
        {cluster?.use && me.kind === 'person' && <button type="button" className="button" onClick={() => void download()} disabled={busy}><Icon name="download" size="xs" /><span>{t('Download kubeconfig')}</span></button>}
        {cluster?.use && me.kind === 'person' && can(me, 'kubernetes:access') && <a className="button" href={href('/clusters/' + enc(cluster.name) + '/pods')}><Icon name="arrow-up-right" size="xs" /><span>{t('Open')}</span></a>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        {editable && <button type="submit" form="cluster-form" className="button primary" disabled={busy || !name.trim()}>{cluster ? t('Save') : t('Add cluster')}</button>}
      </>}>
      {check && (
        <p className={'pill-status ' + (check.authenticated ? 'success' : 'danger')} role="status">
          {check.authenticated ? t('Reachable and authenticated: {version}', { version: check.version || '?' }) : check.reachable ? t('Reachable, but the cluster does not take the credential') : t('Not reachable')}
          {check.user && ' · ' + check.user}{check.problem && ' · ' + check.problem}
        </p>
      )}
      {confirming && (
        <form className="ws-form" onSubmit={download}>
          <p className="muted-text">{t('A credential for kubectl needs a recent sign-in: enter your password again.')}</p>
          <div className="field-pair">
            <Field label={t('Password')} htmlFor="cl-password"><input id="cl-password" type="password" autoComplete="current-password" value={password} autoFocus onChange={e => setPassword(e.target.value)} /></Field>
            <Field label={t('Code')} htmlFor="cl-code" help={t('If you sign in with a second step.')}><input id="cl-code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={e => setCode(e.target.value)} /></Field>
          </div>
          <button type="submit" className="button primary" disabled={busy || !password}>{t('Download kubeconfig')}</button>
        </form>
      )}
      {cluster?.url && (
        <section className="drawer-section">
          <header><h3>{t('Use it with kubectl')}</h3></header>
          <p className="muted-text">{t('Its server through Beacon is {url}. An agent uses its own Beacon token there, with the kubeconfig GET /api/v1/kubernetes/clusters/{name}/kubeconfig writes. Exec and attach need kubectl 1.30 or later.', { url: cluster.url, name: cluster.name })}</p>
        </section>
      )}
      <form id="cluster-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable}>
          {!cluster && <Field label={t('Name')} htmlFor="cl-name"><input id="cl-name" value={name} autoFocus maxLength={63} spellCheck={false} placeholder="prod" onChange={e => setName(e.target.value)} /></Field>}
          <Field label={t('Credential')} help={t('Beacon keeps it sealed and never shows it again.')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Credential')}>
              {cluster && <label><input type="radio" name="cl-kind" checked={kind === 'keep'} onChange={() => setKind('keep')} /> {t('Keep the one set')}</label>}
              <label><input type="radio" name="cl-kind" checked={kind === 'token'} onChange={() => setKind('token')} /> {t('Token')}</label>
              <label><input type="radio" name="cl-kind" checked={kind === 'client_certificate'} onChange={() => setKind('client_certificate')} /> {t('Client certificate')}</label>
              {!cluster && <label><input type="radio" name="cl-kind" checked={kind === 'kubeconfig'} onChange={() => setKind('kubeconfig')} /> {t('A kubeconfig')}</label>}
            </div>
          </Field>
          {kind === 'kubeconfig'
            ? <>
              <Field label={t('Kubeconfig')} htmlFor="cl-kubeconfig" help={t('One context\'s cluster and user are taken. A user that runs a plugin (exec, auth-provider) is refused: give a token or a client certificate. kubectl config view --raw --flatten --minify writes one with its files embedded.')}>
                <textarea id="cl-kubeconfig" className="mono-textarea" rows={8} value={kubeconfig} spellCheck={false} onChange={e => setKubeconfig(e.target.value)} />
              </Field>
              <Field label={t('Context')} htmlFor="cl-context" help={t('Empty: its current context.')}><input id="cl-context" value={context} spellCheck={false} onChange={e => setContext(e.target.value)} /></Field>
            </>
            : <>
              <Field label={t('API server')} htmlFor="cl-server"><input id="cl-server" value={server} spellCheck={false} placeholder="https://k8s.example.com:6443" onChange={e => setServer(e.target.value)} /></Field>
              <Field label={t('CA bundle')} htmlFor="cl-ca" help={t('PEM. Empty: the system\'s roots.')}>
                <textarea id="cl-ca" className="mono-textarea" rows={3} value={ca} spellCheck={false} disabled={insecure} placeholder="-----BEGIN CERTIFICATE-----" onChange={e => setCA(e.target.value)} />
              </Field>
              <label className="check-line"><input type="checkbox" checked={insecure} onChange={e => setInsecure(e.target.checked)} /> {t('Check no certificate (insecure)')}</label>
              {kind === 'token' && <Field label={t('Token')} htmlFor="cl-token"><textarea id="cl-token" className="mono-textarea" rows={3} value={token} spellCheck={false} autoComplete="off" onChange={e => setToken(e.target.value)} /></Field>}
              {kind === 'client_certificate' && <div className="field-pair">
                <Field label={t('Client certificate')} htmlFor="cl-cert"><textarea id="cl-cert" className="mono-textarea" rows={4} value={cert} spellCheck={false} onChange={e => setCert(e.target.value)} /></Field>
                <Field label={t('Its key')} htmlFor="cl-key"><textarea id="cl-key" className="mono-textarea" rows={4} value={key} spellCheck={false} autoComplete="off" onChange={e => setKey(e.target.value)} /></Field>
              </div>}
            </>}
          <label className="check-line"><input type="checkbox" checked={impersonate} onChange={e => setImpersonate(e.target.checked)} /> {t('Impersonate who acts, so the cluster\'s RBAC applies to each person and agent')}</label>
          <Field label={t('Labels')} htmlFor="cl-labels"><input id="cl-labels" value={labels} spellCheck={false} placeholder="env=prod, region=eu" onChange={e => setLabels(e.target.value)} /></Field>
          <Field label={t('Machine groups')}>
            <ul className="member-list">
              {(groups.data?.groups ?? []).map(g => <li key={g.id}><label><input type="checkbox" checked={picked.includes(g.id)} onChange={e => setPicked(e.target.checked ? [...picked, g.id] : picked.filter(x => x !== g.id))} /> {g.path}</label></li>)}
              {groups.data?.groups.length === 0 && <li className="muted-text">{t('No machine groups')}</li>}
            </ul>
          </Field>
          <label className="check-line"><input type="checkbox" checked={critical} disabled={!owner} onChange={e => setCritical(e.target.checked)} /> {t('Core: only an owner changes it, or the mark')}</label>
          <Field label={t('Note')} htmlFor="cl-note"><input id="cl-note" value={note} maxLength={500} onChange={e => setNote(e.target.value)} /></Field>
        </fieldset>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {cluster && requests.data && (
        <section className="drawer-section">
          <header><h3>{t('Its latest requests')}</h3><a href={href('/sessions?machine=' + enc('cluster:' + cluster.name))}>{t('Sessions in its pods')}</a></header>
          {requests.data.entries.length === 0
            ? <p className="muted-text">{t('Nothing has been done on it yet.')}</p>
            : (
              <table className="mini-table">
                <thead><tr><th>{t('When')}</th><th>{t('Who')}</th><th>{t('What')}</th></tr></thead>
                <tbody>
                  {requests.data.entries.map((r, i) => (
                    <tr key={i}>
                      <td className="nowrap"><time dateTime={r.time} title={format.dateTime(r.time)}>{format.relative(r.time)}</time></td>
                      <td>{r.actor}</td>
                      <td><code className="mono-text">{r.detail || r.action}</code>{r.kube?.session && <> · <a href={href('/sessions/' + enc(r.kube.session))}>{t('Session')}</a></>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
        </section>
      )}
      {confirmDialog}
    </Drawer>
  )
}
