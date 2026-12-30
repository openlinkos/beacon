// Groups: teams of people that access rules and shared vault collections name at once. A row opens the group's page
// (/groups/:name): its members, each leading to their own page, and the access rules that name it. A dialog adds
// one or changes its description and members. Everything goes through the REST API (GET/POST /groups, PATCH/DELETE
// /groups/{name}), and its error codes say which field is wrong.
import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { bothNames } from '../../lib/people'
import { href, navigate } from '../../lib/router'
import { useCalled, useCan } from '../../lib/session'
import { DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Menu, ObjectPage, PageHeader, toast, useConfirm, useDraft, Who } from '../../ui'
import type { Column } from '../../ui'
import { enc, ruleTitle } from '../access/types'
import type { AccessRule } from '../access/types'
import { Avatar, NamedMark, PersonName, RolePill } from './parts'

type Group = {
  name: string
  description?: string
  members: string[]
  created: string
  created_by?: string
  updated: string
  updated_by?: string
  version: number
}

type Person = { username: string; display_name: string; role: string; disabled: boolean }

export function GroupsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const admin = useCan('accounts:write')
  const groups = useResource<{ groups: Group[] }>('/groups', { interval: 30_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [adding, toggleAdding, closeAdding] = useOpen()
  const [confirm, confirmDialog] = useConfirm()

  const names = useMemo(() => new Map((people.data?.users ?? []).map(p => [p.username, p.display_name])), [people.data])
  const [editing, toggleEditing, closeEditing] = useOpen()
  const open = selected ? groups.data?.groups.find(g => g.name === selected) : undefined
  const show = (g: Group) => navigate(href('/groups/' + encodeURIComponent(g.name)) + location.search)
  const close = () => navigate(href('/groups') + location.search)

  function remove(list: Group[], done?: () => void) {
    const one = list.length === 1
    confirm({
      title: one ? t('Delete the group {name}?', { name: list[0].name }) : t('Delete {count} groups?', { count: list.length }),
      consequence: t('Access rules and collections that name it no longer reach its members.'),
      confirmLabel: one ? t('Delete group') : t('Delete groups'),
      run: async () => {
        for (const g of list) await api.del(`/groups/${encodeURIComponent(g.name)}`)
        toast(one ? t('Group {name} deleted', { name: list[0].name }) : t('{count} groups deleted', { count: list.length }))
        if (list.some(g => g.name === selected)) close()
        done?.()
        await groups.reload()
      },
    })
  }

  const columns: Column<Group>[] = [
    {
      key: 'name',
      header: t('Name'),
      primary: true,
      width: '28%',
      render: g => <NamedMark icon="users" name={g.name} sub={g.description} />,
      value: g => g.name + ' ' + (g.description ?? ''),
    },
    {
      key: 'members',
      header: t('Members'),
      sortable: true,
      value: g => g.members.length,
      render: g => g.members.length === 0
        ? <span className="muted-text">{t('No members')}</span>
        : g.members.length === 1 ? <Who name={g.members[0]} /> : (
          <span className="member-stack">
            {g.members.slice(0, 5).map(m => <span key={m} title={bothNames({ username: m, display_name: names.get(m) })}><Avatar username={m} name={names.get(m)} /></span>)}
            <span>{g.members.length}</span>
          </span>
        ),
    },
    {
      key: 'updated',
      header: t('Updated'),
      width: '160px',
      value: g => g.updated,
      render: g => <time dateTime={g.updated} title={format.dateTime(g.updated)}>{format.relative(g.updated)}</time>,
      phone: false,
    },
  ]
  if (admin) {
    columns.push({
      key: 'actions',
      header: '',
      sortable: false,
      searchable: false,
      align: 'end',
      width: '56px',
      render: g => <Menu label={t('Actions for {name}', { name: g.name })} items={[{ label: t('Delete'), icon: 'trash', danger: true, onSelect: () => remove([g]) }]} />,
    })
  }

  const addButton = admin && (
    <button type="button" className="button primary" aria-expanded={!!adding} onClick={() => toggleAdding()}>
      <Icon name="plus" size="xs" />
      <span>{t('Add group')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader
        title={t('Groups')}
        actions={addButton}
      />
      <DataTable
        label={t('Groups')}
        rows={groups.data?.groups}
        loading={groups.loading}
        error={groups.error && errorText(groups.error)}
        columns={columns}
        rowKey={g => g.name}
        urlState
        defaultSort={{ key: 'name', dir: 'asc' }}
        searchPlaceholder={t('Search groups')}
        selectable={admin}
        bulkActions={(rows, clear) => (
          <button type="button" className="button btn-sm danger" onClick={() => remove(rows, clear)}>
            <Icon name="trash" size="xs" />
            <span>{t('Delete')}</span>
          </button>
        )}
        onRowClick={show}
        activeKey={selected}
        empty={<EmptyState icon="users" title={t('No groups')} action={addButton} />}
      />
      {selected && groups.data && (
        <GroupPage key={selected} name={selected} group={open} people={people.data?.users} admin={admin} onClose={close}
          onEdit={() => toggleEditing()} onDelete={() => open && remove([open])} />
      )}
      {open && editing && (
        <GroupDialog key={'edit ' + open.name} group={open} people={people.data?.users} onClose={closeEditing}
          onSaved={g => { closeEditing(); groups.setData(d => ({ groups: (d?.groups ?? []).map(x => (x.name === g.name ? g : x)) })) }} />
      )}
      {adding && (
        <GroupDialog
          people={people.data?.users}
          onClose={closeAdding}
          onSaved={async g => {
            closeAdding()
            await groups.reload()
            show(g)
          }}
        />
      )}
      {confirmDialog}
    </div>
  )
}

function GroupPage({ name, group, people, admin, onClose, onEdit, onDelete }: {
  name: string
  group?: Group
  people?: Person[]
  admin: boolean
  onClose: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const rules = useResource<{ rules: AccessRule[] }>('/access-rules')
  const mark = <Mark icon="users" size="lg" />
  if (!group) return <ObjectPage title={name} mark={mark} onClose={onClose}><EmptyState icon="search" title={t('No group called {name}', { name })} /></ObjectPage>
  const known = new Map((people ?? []).map(p => [p.username, p]))
  const members = group.members.map(m => known.get(m) ?? { username: m, display_name: m, role: '', disabled: false })
  const naming = rules.data?.rules.filter(r => r.subjects.some(s => s.kind === 'group' && s.name === name))
  const columns: Column<Person>[] = [
    {
      key: 'name', header: t('Name'), primary: true, value: p => (p.display_name || p.username) + ' ' + p.username,
      render: p => <PersonName username={p.username} name={p.display_name}>{p.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</PersonName>,
    },
  ]
  if (admin) columns.push({ key: 'role', header: t('Role'), width: '160px', value: p => p.role, render: p => <RolePill role={p.role} /> })
  // only who manages people opens one
  const opens: { onRowClick: (p: Person) => void } | { onRowClick?: undefined } = admin ? { onRowClick: p => navigate(href('/people/' + enc(p.username))) } : {}
  const edit = admin && <button type="button" className="button primary" onClick={onEdit}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>
  return (
    <ObjectPage
      title={group.name}
      mark={mark}
      meta={<>{group.description && <span>{group.description}</span>}<span>{t('Updated {when} by {who}', { when: format.relative(group.updated), who: called(group.updated_by) || '–' })}</span></>}
      actions={edit}
      menu={admin ? [{ label: t('Delete group'), icon: 'trash', danger: true, onSelect: onDelete }] : undefined}
      onClose={onClose}
      tabs={[
        {
          key: 'members', label: t('Members'), count: group.members.length,
          render: () => (
            <DataTable
              label={t('Members')}
              rows={members}
              search={members.length > 10}
              rowKey={p => p.username}
              defaultSort={{ key: 'name', dir: 'asc' }}
              columns={columns}
              {...opens}
              empty={<EmptyState icon="user" title={t('No members')} action={edit} />}
            />
          ),
        },
        {
          key: 'rules', label: t('Access rules'), count: naming?.length,
          render: () => (
            <DataTable
              label={t('Access rules')}
              rows={naming}
              loading={rules.loading}
              error={rules.error && errorText(rules.error)}
              search={(naming?.length ?? 0) > 10}
              rowKey={r => r.id}
              defaultSort={{ key: 'name', dir: 'asc' }}
              columns={[
                { key: 'name', header: t('Name'), primary: true, value: r => ruleTitle(t, r), render: r => <NamedMark icon="shield-check" name={ruleTitle(t, r)} sub={r.description} /> },
                { key: 'accounts', header: t('Accounts'), value: r => (r.accounts ?? []).join(' '), render: r => r.accounts?.length ? <span className="tag-list">{r.accounts.map(a => <code key={a} className="mono-text">{a}</code>)}</span> : <span className="muted-text">{t('All')}</span> },
                { key: 'by', header: t('Updated by'), phone: false, value: r => r.updated_by || r.created_by || '', render: r => r.updated_by || r.created_by ? <Who name={(r.updated_by || r.created_by)!} /> : '—' },
              ]}
              onRowClick={r => navigate(href('/access-rules?rule=' + enc(r.id)))}
              empty={<EmptyState icon="shield-check" title={t('No access rules')} />}
            />
          ),
        },
      ]}
    />
  )
}

// GroupDialog makes a group (no group given) or changes one.
function GroupDialog({ group, people, onClose, onSaved }: {
  group?: Group
  people?: Person[]
  onClose: () => void
  onSaved: (g: Group) => void | Promise<void>
}) {
  const { t } = useI18n()
  const [name, setName] = useState(group?.name ?? '')
  const draft = useDraft({ description: group?.description ?? '', members: group?.members ?? [] }, group?.version)
  const { value: { description, members }, set } = draft
  const [filter, setFilter] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<{ field: 'name' | 'members' | 'form'; text: string } | null>(null)

  const q = filter.trim().toLowerCase()
  const candidates = (people ?? [])
    .filter(p => !p.disabled || members.includes(p.username))
    .filter(p => !q || p.username.includes(q) || p.display_name.toLowerCase().includes(q))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem(null)
    try {
      const saved = await draft.save((own, version) => group
        ? api.patch<Group>(`/groups/${encodeURIComponent(group.name)}`, { ...own, if_version: version })
        : api.post<Group>('/groups', { name: name.trim(), description, members }))
      toast(group ? t('Group {name} saved', { name: saved.name }) : t('Group {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      const code = err instanceof ApiError ? err.code : ''
      if (code === 'group.exists') setProblem({ field: 'name', text: t('A group with this name exists already.') })
      else if (code === 'bad_input' && !group) setProblem({ field: 'name', text: t('2 to 64 lower-case letters, digits, dots, dashes or underscores, starting with a letter or digit.') })
      else if (code === 'group.member_unknown') setProblem({ field: 'members', text: t('Someone chosen no longer has an account. Reload the page.') })
      else setProblem({ field: 'form', text: errorText(err) })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      title={group ? t('Edit {name}', { name: group.name }) : t('Add group')}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="group-form" className="button primary" disabled={busy || (group ? !draft.changed : name.trim() === '')}>
            {group ? t('Save') : t('Add group')}
          </button>
        </>
      }
    >
      <form id="group-form" className="ws-form" onSubmit={save}>
        {!group && (
          <Field label={t('Name')} htmlFor="group-name" error={problem?.field === 'name' ? problem.text : undefined}
            help={t('Lower-case, such as ops or db-admins. It cannot be changed later.')}>
            <input id="group-name" value={name} autoFocus autoComplete="off" spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
          </Field>
        )}
        <Field label={t('Description')} htmlFor="group-description">
          <input id="group-description" value={description} maxLength={200} onChange={e => set({ description: e.target.value })} />
        </Field>
        <Field label={t('Members ({count})', { count: members.length })} error={problem?.field === 'members' ? problem.text : undefined}>
          <div className="member-picker">
            <label className="search-input-wrap">
              <Icon name="search" size="xs" />
              <input type="search" value={filter} placeholder={t('Search people')} aria-label={t('Search people')} onChange={e => setFilter(e.target.value)} />
            </label>
            {people === undefined
              ? <p className="muted-text">{t('Loading people…')}</p>
              : (
                <ul className="member-list">
                  {candidates.map(p => (
                    <li key={p.username}>
                      <label>
                        <input
                          type="checkbox"
                          checked={members.includes(p.username)}
                          onChange={e => set({ members: e.target.checked ? [...members, p.username].sort() : members.filter(x => x !== p.username) })}
                        />
                        <PersonName username={p.username} name={p.display_name}>{p.disabled && <span className="pill-status neutral">{t('Disabled')}</span>}</PersonName>
                      </label>
                    </li>
                  ))}
                  {candidates.length === 0 && <li className="muted-text">{t('Nobody matches the search.')}</li>}
                </ul>
              )}
          </div>
        </Field>
        <FormProblem draft={draft} labels={{ description: t('Description'), members: t('Members') }} error={problem?.field === 'form' && problem.text} />
      </form>
    </Dialog>
  )
}
