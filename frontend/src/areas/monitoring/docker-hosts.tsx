// Docker hosts: the Docker Engines on TCP that docker monitors may name, in place of the Engine on each
// probe location's own host. A table page (with how many monitors name each) whose rows open a drawer to
// see or change one. The TLS files are file names in the probes' secrets directory, never their contents.
// REST: /config/docker_hosts (with if_version), /monitors (for the counts).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Menu, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { Check } from './monitor-form'
import type { DockerHost, MonitorList } from './shared'

type Row = DockerHost & { monitors: number }

export function DockerHostsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<{ version: number; docker_hosts?: DockerHost[] }>('/config/docker_hosts', { interval: 60_000 })
  const monitors = useResource<MonitorList>('/monitors', { interval: 60_000 })
  const [adding, setAdding] = useState(false)
  const using = new Map<string, number>()
  for (const m of monitors.data?.monitors ?? []) if (m.docker?.host) using.set(m.docker.host, (using.get(m.docker.host) ?? 0) + 1)
  const rows: Row[] | undefined = list.data && (list.data.docker_hosts ?? []).map(h => ({ ...h, monitors: using.get(h.name) ?? 0 }))
  const close = () => navigate(href('/docker-hosts'))
  const open = selected ? rows?.find(h => h.name === selected) : undefined

  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Docker host'), primary: true, value: h => h.name + ' ' + h.address,
      render: h => (
        <span className="mon-alert-title">
          <strong>{h.name}</strong>
          <small className="muted-text">{h.address}</small>
        </span>
      ),
    },
    { key: 'tls', header: t('Security'), value: h => tlsWords(t, h), phone: false },
    { key: 'monitors', header: t('Monitors'), value: h => h.monitors },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Add Docker host')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Docker hosts')} subtitle={t('Docker Engines on TCP that docker monitors may ask, in place of the Engine on each location’s own host.')} actions={add} />
      <DataTable
        label={t('Docker hosts')}
        rows={rows}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={h => h.name}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search Docker hosts')}
        onRowClick={h => navigate(href('/docker-hosts/' + encodeURIComponent(h.name)))}
        activeKey={selected}
        empty={<EmptyState icon="container" title={t('No Docker hosts yet')} action={add}>{t('Without one, a docker monitor asks the Docker Engine on the host of each location that checks it.')}</EmptyState>}
      />
      {adding && <DockerHostDrawer version={list.data?.version ?? 0} editable onClose={() => setAdding(false)} onSaved={async name => { setAdding(false); await list.reload(); navigate(href('/docker-hosts/' + encodeURIComponent(name))) }} />}
      {selected && list.data && (open
        ? <DockerHostDrawer key={open.name} host={open} version={list.data.version} editable={canWrite} onClose={close} onSaved={async () => { await list.reload() }} onDeleted={async () => { close(); await list.reload() }} />
        : <Drawer open title={selected} onClose={close}><EmptyState icon="search" title={t('There is no Docker host {name}.', { name: selected })} /></Drawer>)}
    </div>
  )
}

function tlsWords(t: (s: string) => string, h: DockerHost): string {
  if (!h.tls) return t('No TLS')
  if (h.ignore_tls) return t('TLS, any certificate')
  return h.cert_file ? t('TLS, client certificate') : 'TLS'
}

function DockerHostDrawer({ host, version, editable, onClose, onSaved, onDeleted }: {
  host?: Row
  version: number
  editable: boolean
  onClose: () => void
  onSaved: (name: string) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t } = useI18n()
  const [name, setName] = useState(host?.name ?? '')
  const [address, setAddress] = useState(host?.address ?? '')
  const [tls, setTLS] = useState(!!host?.tls)
  const [ignore, setIgnore] = useState(!!host?.ignore_tls)
  const [ca, setCA] = useState(host?.ca_file ?? '')
  const [cert, setCert] = useState(host?.cert_file ?? '')
  const [key, setKey] = useState(host?.key_file ?? '')
  const [serverName, setServerName] = useState(host?.server_name ?? '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [confirm, confirmDialog] = useConfirm()
  const value: DockerHost = {
    name: (host?.name ?? name).trim(), address: address.trim(), tls: tls || undefined,
    ignore_tls: (tls && ignore) || undefined, ca_file: (tls && !ignore && ca.trim()) || undefined,
    cert_file: (tls && cert.trim()) || undefined, key_file: (tls && key.trim()) || undefined, server_name: (tls && !ignore && serverName.trim()) || undefined,
  }
  const fields = ['address', 'tls', 'ignore_tls', 'ca_file', 'cert_file', 'key_file', 'server_name'] as const
  const changed = !host || fields.some(f => (value[f] ?? '') !== (host[f] ?? ''))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await api.put('/config/docker_hosts/' + encodeURIComponent(value.name), value, { query: { if_version: version } })
      toast(host ? t('Docker host {name} saved', { name: value.name }) : t('Docker host {name} added', { name: value.name }))
      await onSaved(value.name)
    } catch (err) {
      setProblem(err instanceof ApiError && err.code === 'config.conflict' ? t('Someone changed the configuration meanwhile. Reload the page and make your change again.') : errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the Docker host {name}?', { name: host!.name }),
    consequence: t('Monitors that name it must name another first, or ask the Engine on each location’s own host.'),
    confirmLabel: t('Remove Docker host'),
    run: async () => {
      await api.del('/config/docker_hosts/' + encodeURIComponent(host!.name), { query: { if_version: version } })
      toast(t('Docker host {name} removed', { name: host!.name }))
      await onDeleted?.()
    },
  })

  return (
    <Drawer open title={host ? host.name : t('Add Docker host')} subtitle={host?.address} onClose={onClose} footer={editable && (
      <>
        {host && <span className="drawer-foot-start"><Menu items={[{ label: t('Remove Docker host'), icon: 'trash', danger: true, onSelect: remove }]} /></span>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="docker-host-form" className="button primary" disabled={busy || !changed || !value.name || !value.address}>{host ? t('Save') : t('Add Docker host')}</button>
      </>
    )}>
      <form id="docker-host-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable} className="mon-fieldset">
          {!host && (
            <Field label={t('Name')} htmlFor="dh-name" help={t('Lower-case, such as build-1. Monitors name the host with it; it cannot be changed.')}>
              <input id="dh-name" required value={name} spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
            </Field>
          )}
          <Field label={t('Address')} htmlFor="dh-address" help={t('The Engine on TCP, as DOCKER_HOST names it: 2376 with TLS, 2375 without.')}>
            <input id="dh-address" required value={address} placeholder="tcp://docker.example.com:2376" spellCheck={false} onChange={e => setAddress(e.target.value)} />
          </Field>
          <Check label={t('Over TLS')} checked={tls} onChange={setTLS} />
          {tls && (
            <>
              <p className="muted-text">{t('As docker --tlsverify: the probes check the Engine’s certificate and show it their own. The files are names in each probe’s secrets directory, never their contents.')}</p>
              <div className="form-row">
                <Field label={t('Certificate file')} htmlFor="dh-cert" help={t('In PEM: a file name in the probes’ secrets directory.')}>
                  <input id="dh-cert" value={cert} placeholder="docker-cert.pem" spellCheck={false} onChange={e => setCert(e.target.value)} />
                </Field>
                <Field label={t('Key file')} htmlFor="dh-key" help={t('In PEM; it may be the certificate’s own file.')}>
                  <input id="dh-key" value={key} placeholder="docker-key.pem" spellCheck={false} onChange={e => setKey(e.target.value)} />
                </Field>
              </div>
              <Check label={t('Accept any certificate')} checked={ignore} onChange={setIgnore} />
              {!ignore && (
                <div className="form-row">
                  <Field label={t('CA file')} htmlFor="dh-ca" help={t('The probes’ own roots when left empty.')}><input id="dh-ca" value={ca} placeholder="docker-ca.pem" spellCheck={false} onChange={e => setCA(e.target.value)} /></Field>
                  <Field label={t('Server name')} htmlFor="dh-sni" help={t('The address’s host when left empty.')}><input id="dh-sni" value={serverName} spellCheck={false} onChange={e => setServerName(e.target.value)} /></Field>
                </div>
              )}
            </>
          )}
        </fieldset>
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}
