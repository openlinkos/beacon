// Account templates, as JumpServer's: a machine account (its name and a note on what it may do there)
// described once and added to many machines at once, chosen by name, by group or by label, each machine
// checked and recorded as its own change. A template keeps no password or key: machines trust Beacon's
// certificate authority. Its machines are those with an account of its name, and removing it leaves
// their accounts as they are. A table page; a row opens the template (?template=NAME).
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Modal, PageHeader, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { reportChange } from './machines'
import type { MachineResult } from './machines'
import { enc } from './types'
import type { AccountTemplate, MachineGroup, MachineList } from './types'

export function AccountTemplatesPage() {
  const { t, format } = useI18n()
  const writer = useCan('machines:write')
  const list = useResource<{ templates: AccountTemplate[] }>('/account-templates')
  const open = useQueryParam('template')
  const [adding, setAdding] = useState(false)
  const selected = list.data?.templates.find(x => x.name === open)

  const columns: Column<AccountTemplate>[] = [
    {
      key: 'name', header: t('Account'), primary: true, width: '40%', value: x => x.name + ' ' + (x.note ?? ''),
      render: x => (
        <span className="machine-name">
          <span className="machine-title"><code className="mono-text">{x.name}</code></span>
          {x.note && <small title={x.note}>{x.note}</small>}
        </span>
      ),
    },
    { key: 'machines', header: t('Machines'), value: x => x.machines.length, render: x => x.machines.length ? t('{count} machines', { count: x.machines.length }) : <span className="muted-text">{t('None yet')}</span> },
    { key: 'added', header: t('Added'), phone: false, value: x => x.created, render: x => format.relative(x.created) + (x.created_by ? ' · ' + x.created_by : '') },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Account templates')}
        subtitle={t('A machine account described once and added to many machines at once. It keeps no password or key: machines trust Beacon\'s certificate authority.')}
        actions={writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add account template')}</span></button>} />
      <DataTable label={t('Account templates')} rows={list.data?.templates} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={x => x.name} urlState searchPlaceholder={t('Search account templates')} onRowClick={x => setQuery({ template: x.name })} activeKey={open}
        empty={<EmptyState icon="user" title={t('No account templates')}>{t('Describe an account once, such as deploy with what it may do, and add it to the machines of a group or with a label in one go.')}</EmptyState>} />
      {adding && <TemplateForm onClose={() => setAdding(false)} onSaved={async x => { setAdding(false); await list.reload(); setQuery({ template: x.name }) }} />}
      {selected && <TemplateDrawer key={selected.name} template={selected} onClose={() => setQuery({ template: null })} onChanged={async () => { await list.reload() }} />}
    </div>
  )
}

// TemplateForm adds a template, or changes one's note.
function TemplateForm({ template, onClose, onSaved }: { template?: AccountTemplate; onClose: () => void; onSaved: (x: AccountTemplate) => void | Promise<void> }) {
  const { t } = useI18n()
  const [name, setName] = useState(template?.name ?? '')
  const [note, setNote] = useState(template?.note ?? '')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const saved = template
        ? await api.patch<AccountTemplate>('/account-templates/' + enc(template.name), { note })
        : await api.post<AccountTemplate>('/account-templates', { name, note })
      toast(template ? t('Account template {name} saved', { name: saved.name }) : t('Account template {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={template ? t('Edit {name}', { name: template.name }) : t('Add account template')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="account-template-form" className="button primary" disabled={busy || !name.trim()}>{template ? t('Save') : t('Add account template')}</button>
      </>}>
      <form id="account-template-form" className="ws-form" onSubmit={save}>
        <Field label={t('Account')} htmlFor="at-name">
          <input id="at-name" value={name} autoFocus={!template} disabled={!!template} maxLength={32} placeholder="deploy" spellCheck={false} onChange={e => setName(e.target.value.trim())} />
        </Field>
        <Field label={t('What it may do')} htmlFor="at-note">
          <input id="at-note" value={note} autoFocus={!!template} maxLength={200} placeholder={t('What it may do there')} onChange={e => setNote(e.target.value)} />
        </Field>
        <p className="field-help">{template
          ? t('The machines that have the account keep their own note; the new one goes with the account where it is added next.')
          : t('Only the account\'s name and what it may do: each connection signs in with a certificate valid for minutes, so there is no password to keep.')}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
  )
}

// TemplateDrawer is one template: what it is, the machines with its account, and adding it to more.
function TemplateDrawer({ template, onClose, onChanged }: { template: AccountTemplate; onClose: () => void; onChanged: () => void | Promise<void> }) {
  const { t, format } = useI18n()
  const writer = useCan('machines:write')
  const me = useMe()
  const [editing, setEditing] = useState(false)
  const [applying, setApplying] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  function remove() {
    const n = template.machines.length
    confirm({
      title: t('Remove the account template {name}?', { name: template.name }),
      consequence: n
        ? t('Removing a template changes no machine: the {count} machines with the account {name} keep it. Take it away on Machines, with Accounts over the machines chosen.', { count: n, name: template.name })
        : t('No machine has the account {name}; removing the template changes no machine.', { name: template.name }),
      confirmLabel: t('Remove account template'),
      run: async () => {
        await api.del('/account-templates/' + enc(template.name))
        toast(t('Account template {name} removed; its machines keep the account', { name: template.name }))
        onClose()
        await onChanged()
      },
    })
  }
  return (
    <Drawer open title={template.name} subtitle={template.note} onClose={onClose}
      footer={writer && <>
        <button type="button" className="button danger drawer-foot-start" onClick={remove}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>
        <button type="button" className="button" onClick={() => setEditing(true)}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
        {me.kind === 'person' && <button type="button" className="button primary" onClick={() => setApplying(true)}><Icon name="plus" size="xs" /><span>{t('Add to machines')}</span></button>}
      </>}>
      <dl className="facts">
        <div><dt>{t('Account')}</dt><dd className="fact-mono">{template.name}</dd></div>
        <div><dt>{t('Added')}</dt><dd>{format.dateTime(template.created)}{template.created_by ? ' · ' + template.created_by : ''}</dd></div>
        <div className="fact-wide"><dt>{t('What it may do')}</dt><dd>{template.note || <span className="muted-text">{t('No note')}</span>}</dd></div>
      </dl>
      <section className="drawer-section">
        <header><h3>{t('Machines with this account')}</h3></header>
        {template.machines.length
          ? <p className="tag-list">{template.machines.map(m => <a key={m} href={href('/machines/' + enc(m))}>{m}</a>)}</p>
          : <p className="muted-text">{t('No machine has it yet: add it to machines chosen, or to a group\'s or a label\'s.')}</p>}
      </section>
      {editing && <TemplateForm template={template} onClose={() => setEditing(false)} onSaved={async () => { setEditing(false); await onChanged() }} />}
      {applying && <ApplyTemplate template={template} onClose={() => setApplying(false)} onDone={async results => { setApplying(false); reportChange(t, results); await onChanged() }} />}
      {confirmDialog}
    </Drawer>
  )
}

type Choice = 'machines' | 'group' | 'label'

// ApplyTemplate adds the template's account to machines chosen one by one, to a group's (and the groups
// under it), or to those with a label (POST /account-templates/{name}/apply).
function ApplyTemplate({ template, onClose, onDone }: { template: AccountTemplate; onClose: () => void; onDone: (results: MachineResult[]) => void | Promise<void> }) {
  const { t } = useI18n()
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [choice, setChoice] = useState<Choice>('machines')
  const [picked, setPicked] = useState<string[]>([])
  const [filter, setFilter] = useState('')
  const [group, setGroup] = useState('')
  const [label, setLabel] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const shown = useMemo(() => (machines.data?.machines ?? []).filter(m => m.name.includes(filter.trim().toLowerCase())), [machines.data, filter])
  const allGroups = groups.data?.groups ?? []
  const [key, value] = label.split('=', 2)
  const ready = choice === 'machines' ? picked.length > 0 : choice === 'group' ? !!(group || allGroups[0]) : !!key?.trim()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = choice === 'machines' ? { names: picked }
      : choice === 'group' ? { groups: [group || allGroups[0].id] }
        : { labels: [{ key: key.trim(), value: (value ?? '').trim() }] }
    try {
      const out = await api.post<{ results: MachineResult[] }>('/account-templates/' + enc(template.name) + '/apply', body)
      await onDone(out.results)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const has = new Set(template.machines)
  return (
    <Modal open title={t('Add {name} to machines', { name: template.name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="apply-template-form" className="button primary" disabled={busy || !ready}>{t('Add the account')}</button>
      </>}>
      <form id="apply-template-form" className="ws-form" onSubmit={save}>
        <div className="segmented-choice" role="radiogroup" aria-label={t('Which machines')}>
          <label><input type="radio" name="at-choice" checked={choice === 'machines'} onChange={() => setChoice('machines')} /> {t('Machines I choose')}</label>
          <label><input type="radio" name="at-choice" checked={choice === 'group'} onChange={() => setChoice('group')} /> {t('A group\'s machines')}</label>
          <label><input type="radio" name="at-choice" checked={choice === 'label'} onChange={() => setChoice('label')} /> {t('Machines with a label')}</label>
        </div>
        {choice === 'machines' && (
          <>
            <input type="search" className="filter-input" value={filter} placeholder={t('Search machines')} aria-label={t('Search machines')} onChange={e => setFilter(e.target.value)} />
            <ul className="member-list">
              {shown.map(m => (
                <li key={m.name}>
                  <label>
                    <input type="checkbox" checked={picked.includes(m.name)} disabled={has.has(m.name)}
                      onChange={e => setPicked(p => (e.target.checked ? [...p, m.name] : p.filter(x => x !== m.name)))} />
                    <span>{m.name}</span>
                    {has.has(m.name) && <small className="muted-text">{t('Has it')}</small>}
                  </label>
                </li>
              ))}
            </ul>
          </>
        )}
        {choice === 'group' && (
          <Field label={t('Machine group')} htmlFor="at-group">
            {allGroups.length === 0
              ? <p className="muted-text">{t('There are no machine groups yet.')}</p>
              : (
                <select id="at-group" value={group || allGroups[0].id} onChange={e => setGroup(e.target.value)}>
                  {allGroups.map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
                </select>
              )}
          </Field>
        )}
        {choice === 'label' && (
          <Field label={t('Label')} htmlFor="at-label">
            <input id="at-label" value={label} placeholder="env=prod" spellCheck={false} onChange={e => setLabel(e.target.value.trim())} />
          </Field>
        )}
        <p className="field-help">{t('A machine that has the account already keeps it as it is. Each machine must have the account and trust Beacon\'s certificate authority for it: What the machine needs, on its page, says how.')}</p>
        <p className="field-help">{t('Each machine is checked and recorded as its own change: a core machine is changed only by an owner, and accounts only by a person.')}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
  )
}
