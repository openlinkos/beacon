// Docker hosts: the Docker Engines on TCP that docker monitors may name, in place of the Engine on each probe
// location's own host. A list (with how many monitors name each) whose rows open one's settings in a dialog. The TLS
// files are file names in the probes' secrets directory, never their contents. REST: /config/docker_hosts (with
// if_version), /monitors (for the counts).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { shut } from '../../lib/panels'
import { href, navigate } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, FormProblem, Mark, PageHeader, toast, useConfirm, useDraft, useOpen } from '../../ui'
import type { Column } from '../../ui'
import { Check } from './monitor-form'
import { RowName } from './shared'
import type { DockerHost, MonitorList } from './shared'

type Row = DockerHost & { monitors: number }

export function DockerHostsPage({ selected }: { selected?: string }) {
  const { t } = useI18n()
  const canWrite = useCan('config:write')
  const list = useResource<{ version: number; docker_hosts?: DockerHost[] }>('/config/docker_hosts', { interval: 60_000 })
  const monitors = useResource<MonitorList>('/monitors', { interval: 60_000 })
  const [adding, toggleAdding, closeAdding] = useOpen()
  const using = new Map<string, number>()
  for (const m of monitors.data?.monitors ?? []) if (m.docker?.host) using.set(m.docker.host, (using.get(m.docker.host) ?? 0) + 1)
  const rows: Row[] | undefined = list.data && (list.data.docker_hosts ?? []).map(h => ({ ...h, monitors: using.get(h.name) ?? 0 }))
  const open = (name: string) => navigate(href('/docker-hosts/' + encodeURIComponent(name)) + location.search)
  const close = () => navigate(href('/docker-hosts') + location.search)
  const shown = selected ? rows?.find(h => h.name === selected) : undefined

  const columns: Column<Row>[] = [
    {
      key: 'name', header: t('Docker host'), primary: true, value: h => h.name + ' ' + h.address,
      render: h => <RowName mark={<Mark icon="container" size="sm" quiet />} name={h.name} sub={h.address} />,
    },
    { key: 'tls', header: t('Security'), width: '240px', value: h => tlsWords(t, h), phone: false },
    { key: 'monitors', header: t('Monitors'), width: '110px', align: 'end', phone: false, searchable: false, value: h => h.monitors },
  ]

  const add = canWrite && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" />
      <span>{t('Add Docker host')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader title={t('Docker hosts')} actions={add} />
      <DataTable
        label={t('Docker hosts')}
        rows={rows}
        loading={list.loading}
        error={list.error && errorText(list.error)}
        columns={columns}
        rowKey={h => h.name}
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search Docker hosts')}
        onRowClick={h => open(h.name)}
        activeKey={selected}
        empty={<EmptyState icon="container" title={t('No Docker hosts')} action={add} />}
      />
      {adding && <DockerHostForm version={list.data?.version ?? 0} editable onClose={closeAdding} onSaved={async name => { closeAdding(); await list.reload(); open(name) }} />}
      {selected && list.data && (shown
        ? <DockerHostForm key={shown.name} host={shown} version={list.data.version} editable={canWrite} onClose={close} onSaved={async () => { await list.reload() }} onDeleted={async () => { close(); await list.reload() }} />
        : <Dialog title={selected} onClose={close}><EmptyState icon="search" title={t('No Docker host {name}', { name: selected })} /></Dialog>)}
    </div>
  )
}

function tlsWords(t: (s: string) => string, h: DockerHost): string {
  if (!h.tls) return t('No TLS')
  if (h.ignore_tls) return t('TLS, any certificate')
  return h.cert_file ? t('TLS, client certificate') : 'TLS'
}

function DockerHostForm({ host, version, editable, onClose, onSaved, onDeleted }: {
  host?: Row
  version: number
  editable: boolean
  onClose: () => void
  onSaved: (name: string) => void | Promise<void>
  onDeleted?: () => void | Promise<void>
}) {
  const { t } = useI18n()
  const [name, setName] = useState(host?.name ?? '')
  const draft = useDraft({
    address: host?.address ?? '', tls: !!host?.tls, ignore_tls: !!host?.ignore_tls, ca_file: host?.ca_file ?? '', cert_file: host?.cert_file ?? '', key_file: host?.key_file ?? '',
    server_name: host?.server_name ?? '',
  }, version)
  const { value: v, set } = draft
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const [confirm, confirmDialog] = useConfirm()
  const value: DockerHost = {
    name: (host?.name ?? name).trim(), address: v.address.trim(), tls: v.tls || undefined,
    ignore_tls: (v.tls && v.ignore_tls) || undefined, ca_file: (v.tls && !v.ignore_tls && v.ca_file.trim()) || undefined,
    cert_file: (v.tls && v.cert_file.trim()) || undefined, key_file: (v.tls && v.key_file.trim()) || undefined, server_name: (v.tls && !v.ignore_tls && v.server_name.trim()) || undefined,
  }
  const labels = {
    address: t('Address'), tls: t('Over TLS'), ignore_tls: t('Accept any certificate'), ca_file: t('CA file'), cert_file: t('Certificate file'), key_file: t('Key file'),
    server_name: t('Server name'),
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      await draft.save((_, version) => api.put('/config/docker_hosts/' + encodeURIComponent(value.name), value, { query: { if_version: version } }))
      toast(host ? t('Docker host {name} saved', { name: value.name }) : t('Docker host {name} added', { name: value.name }))
      await onSaved(value.name)
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const remove = () => confirm({
    title: t('Remove the Docker host {name}?', { name: host!.name }),
    consequence: t('Monitors that use it must be moved to another host first.'),
    confirmLabel: t('Remove Docker host'),
    run: async () => {
      await api.del('/config/docker_hosts/' + encodeURIComponent(host!.name), { query: { if_version: version } })
      toast(t('Docker host {name} removed', { name: host!.name }))
      await onDeleted?.()
    },
  })

  return (
    <Dialog title={host ? host.name : t('Add Docker host')} onClose={onClose} footer={editable && (
      <>
        {host && <button type="button" className="button danger dialog-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove Docker host')}</span></button>}
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="docker-host-form" className="button primary" disabled={busy || (!!host && !draft.changed) || !value.name || !value.address}>{host ? t('Save') : t('Add Docker host')}</button>
      </>
    )}>
      <form id="docker-host-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable} className="mon-fieldset">
          {!host && (
            <Field label={t('Name')} htmlFor="dh-name" help={t('Lower-case, such as build-1, and fixed once saved.')}>
              <input id="dh-name" required value={name} spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
            </Field>
          )}
          <Field label={t('Address')} htmlFor="dh-address" help={t('As in DOCKER_HOST, port 2376 with TLS, 2375 without.')}>
            <input id="dh-address" required value={v.address} placeholder="tcp://docker.example.com:2376" spellCheck={false} onChange={e => set({ address: e.target.value })} />
          </Field>
          <Check label={t('Over TLS')} checked={v.tls} onChange={tls => set({ tls })} />
          {v.tls && (
            <>
              <div className="form-row">
                <Field label={t('Certificate file')} htmlFor="dh-cert" help={t('A PEM file name in the probes’ secrets directory.')}>
                  <input id="dh-cert" value={v.cert_file} placeholder="docker-cert.pem" spellCheck={false} onChange={e => set({ cert_file: e.target.value })} />
                </Field>
                <Field label={t('Key file')} htmlFor="dh-key" help={t('A PEM file name, which may be the certificate file.')}>
                  <input id="dh-key" value={v.key_file} placeholder="docker-key.pem" spellCheck={false} onChange={e => set({ key_file: e.target.value })} />
                </Field>
              </div>
              <Check label={t('Accept any certificate')} checked={v.ignore_tls} onChange={on => set({ ignore_tls: on })} />
              {!v.ignore_tls && (
                <div className="form-row">
                  <Field label={t('CA file')} htmlFor="dh-ca" help={t('The probes’ own roots when left empty.')}><input id="dh-ca" value={v.ca_file} placeholder="docker-ca.pem" spellCheck={false} onChange={e => set({ ca_file: e.target.value })} /></Field>
                  <Field label={t('Server name')} htmlFor="dh-sni" help={t('The address’s host when left empty.')}><input id="dh-sni" value={v.server_name} spellCheck={false} onChange={e => set({ server_name: e.target.value })} /></Field>
                </div>
              )}
            </>
          )}
        </fieldset>
        <FormProblem draft={draft} labels={labels} error={problem} />
      </form>
      {confirmDialog}
    </Dialog>
  )
}
