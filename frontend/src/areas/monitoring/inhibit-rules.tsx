// Inhibit rules, as Alertmanager has them: while an alert that matches a rule's source fires, the alerts that match
// its target and have the same values of the equal labels are inhibited, kept and shown but nobody is told of them.
// The list, and a rule in a dialog: its name, the source matchers, the target matchers and the equal labels. They
// are the settings' routing.inhibit, changed one at a time with the settings' version. REST: /inhibit-rules.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useCan } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, Menu, PageHeader, Tag, shut, toast, useConfirm, useOpen } from '../../ui'
import type { Column } from '../../ui'
import { complete, MatcherRows, MatcherTags, parseMatcher } from './matchers'
import type { Matcher } from './matchers'
import { settingsProblem } from './rule-channels'

type Rule = { id: string; name?: string; source: string[]; target: string[]; equal?: string[] }
type List = { version: number; rules: Rule[] }

export function InhibitRulesPage() {
  const { t } = useI18n()
  const canSave = useCan('accounts:write')
  const list = useResource<List>('/inhibit-rules')
  const [form, toggleForm, closeForm] = useOpen<string>() // the rule being edited, by its id, or a new one ('+')
  const [confirm, confirmDialog] = useConfirm()
  const rules = list.data?.rules
  const editing = rules?.find(r => r.id === form)

  const remove = (r: Rule) => confirm({
    title: t('Remove the rule {name}?', { name: called(r) }),
    consequence: t('The alerts it inhibits notify as new alerts.'),
    confirmLabel: t('Remove rule'),
    run: async () => {
      await api.del('/inhibit-rules/' + encodeURIComponent(r.id), { query: { if_version: list.data?.version } })
      toast(t('Rule {name} removed', { name: called(r) }))
      await list.reload()
    },
  })

  const columns: Column<Rule>[] = [
    { key: 'name', header: t('Name'), primary: true, width: '22%', value: called, render: r => <strong>{called(r)}</strong> },
    { key: 'source', header: t('Source alert'), sortable: false, value: r => r.source.join(' '), render: r => <MatcherTags matchers={r.source.map(parseMatcher)} /> },
    { key: 'target', header: t('Inhibited alerts'), sortable: false, value: r => r.target.join(' '), render: r => <MatcherTags matchers={r.target.map(parseMatcher)} /> },
    { key: 'equal', header: t('Equal labels'), sortable: false, value: r => (r.equal ?? []).join(' '), render: r => <span className="tag-list">{(r.equal ?? []).map(l => <Tag key={l} name={l} />)}</span> },
  ]
  if (canSave) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '56px',
      render: r => <Menu label={t('Actions for {name}', { name: called(r) })} items={[
        { label: t('Edit'), icon: 'edit', onSelect: () => toggleForm(r.id) },
        { label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(r) },
      ]} />,
    })
  }
  const add = canSave && (
    <button type="button" className="button primary" aria-expanded={form === '+'} onClick={() => toggleForm('+')}><Icon name="plus" size="xs" /><span>{t('Add rule')}</span></button>
  )
  return (
    <div className="page-stack">
      <PageHeader title={t('Inhibit rules')} actions={add} />
      <DataTable label={t('Inhibit rules')} rows={rules} loading={list.loading} error={list.error && errorText(list.error)} columns={columns} rowKey={r => r.id}
        search={(rules?.length ?? 0) > 10} searchPlaceholder={t('Search rules')} onRowClick={r => toggleForm(r.id)} activeKey={form ?? undefined}
        empty={<EmptyState icon="layers" title={t('No inhibit rules')} action={add} />} />
      {list.data && (editing || form === '+') && (
        <RuleDialog key={form} rule={editing} version={list.data.version} canSave={canSave} onClose={closeForm} onSaved={async () => { await list.reload(); closeForm() }} />
      )}
      {confirmDialog}
    </div>
  )
}

// What a rule is called: its name, or what it does, from the values its matchers ask for (critical → warning).
const side = (matchers: string[]) => matchers.map(parseMatcher).map(m => (m.op === '=' || m.op === '=~' ? m.value : m.name + m.op + m.value)).join(' ')
const called = (r: Rule) => r.name || side(r.source) + ' → ' + side(r.target)

const blank: Matcher = { name: '', op: '=', value: '' }

function RuleDialog({ rule, version, canSave, onClose, onSaved }: { rule?: Rule; version: number; canSave: boolean; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const [name, setName] = useState(rule?.name ?? '')
  const [source, setSource] = useState<Matcher[]>(rule ? rule.source.map(parseMatcher) : [{ name: 'severity', op: '=', value: 'critical' }])
  const [target, setTarget] = useState<Matcher[]>(rule ? rule.target.map(parseMatcher) : [{ ...blank, name: 'severity', value: 'warning' }])
  const [equal, setEqual] = useState((rule?.equal ?? ['alertname', 'machine']).join(', '))
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    const body = { name: name.trim(), source: complete(source), target: complete(target), equal: equal.split(/[\s,]+/).filter(Boolean), if_version: version }
    try {
      if (rule) await api.put('/inhibit-rules/' + encodeURIComponent(rule.id), body)
      else await api.post('/inhibit-rules', body)
      toast(rule ? t('Rule {name} saved', { name: body.name || called(rule) }) : t('Rule added'))
      await onSaved()
    } catch (err) {
      setProblem(settingsProblem(t, err))
      setBusy(false)
    }
  }

  return (
    <Dialog title={!rule ? t('Add rule') : canSave ? t('Edit {name}', { name: called(rule) }) : called(rule)} onClose={onClose} footer={canSave && (
      <>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="inhibit-form" className="button primary" disabled={busy || complete(source).length === 0 || complete(target).length === 0}>{t('Save')}</button>
      </>
    )}>
      <form id="inhibit-form" className="ws-form" onSubmit={e => void save(e)}>
        <Field label={t('Name')} htmlFor="inhibit-name">
          <input id="inhibit-name" maxLength={64} autoComplete="off" autoFocus={!rule} value={name} disabled={!canSave} onChange={e => setName(e.target.value)} />
        </Field>
        <Field label={t('Source alert')} htmlFor="inhibit-source" help={t('While an alert that matches all of these fires.')}>
          <MatcherRows id="inhibit-source" value={source} onChange={setSource} disabled={!canSave} />
        </Field>
        <Field label={t('Inhibited alerts')} htmlFor="inhibit-target" help={t('Nobody is told of the alerts that match all of these.')}>
          <MatcherRows id="inhibit-target" value={target} onChange={setTarget} disabled={!canSave} />
        </Field>
        <Field label={t('Equal labels')} htmlFor="inhibit-equal" help={t('Comma-separated. The two alerts must have the same value of each.')}>
          <input id="inhibit-equal" className="mono-input" spellCheck={false} autoComplete="off" value={equal} disabled={!canSave} onChange={e => setEqual(e.target.value)} />
        </Field>
        {problem.split('\n').filter(Boolean).map((p, i) => <p key={i} className="operation-error" role="alert">{p}</p>)}
      </form>
    </Dialog>
  )
}
