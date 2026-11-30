// Groups: teams of people that access rules and shared vault collections name at once. A table page
// (search, sort, bulk delete) whose rows open a drawer to see or edit one group; the address carries
// the open group (/groups/ops), so back, forward and links work. Everything goes through the REST API
// (GET/POST /groups, PATCH/DELETE /groups/{name}), and its error codes say which field is wrong.
//
// This page is the worked example for the areas: copy its shape.
import { useEffect, useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, navigate } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, Menu, PageHeader, Tag, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'

type Group = {
  name: string
  description?: string
  members: string[]
  created: string
  created_by?: string
  updated: string
  updated_by?: string
}

type Person = { username: string; display_name: string; role: string; disabled: boolean }

export function GroupsPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const admin = useCan('accounts:write')
  const groups = useResource<{ groups: Group[] }>('/groups', { interval: 30_000 })
  const people = useResource<{ users: Person[] }>(admin ? '/users' : null)
  const [adding, setAdding] = useState(false)
  const [confirm, confirmDialog] = useConfirm()

  const names = useMemo(() => new Map((people.data?.users ?? []).map(p => [p.username, p.display_name])), [people.data])
  const open = selected ? groups.data?.groups.find(g => g.name === selected) : undefined
  const close = () => navigate(href('/groups') + location.search)

  function remove(list: Group[], done?: () => void) {
    const one = list.length === 1
    confirm({
      title: one ? t('Delete the group {name}?', { name: list[0].name }) : t('Delete {count} groups?', { count: list.length }),
      consequence: t('Access rules and vault collections that name a deleted group no longer reach its members through it. The people themselves are not changed.'),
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
      render: g => (
        <span className="group-name">
          <strong>{g.name}</strong>
          {g.description && <small>{g.description}</small>}
        </span>
      ),
      value: g => g.name + ' ' + (g.description ?? ''),
    },
    {
      key: 'members',
      header: t('Members'),
      sortable: true,
      value: g => g.members.length,
      render: g => g.members.length === 0
        ? <span className="muted-text">{t('No members')}</span>
        : (
          <span className="tag-list">
            {g.members.slice(0, 4).map(m => <Tag key={m} name={names.get(m) || m} />)}
            {g.members.length > 4 && <Tag name={t('+{count} more', { count: g.members.length - 4 })} />}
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
      render: g => (
        <Menu
          label={t('Actions for {name}', { name: g.name })}
          items={[
            { label: t('Edit'), icon: 'edit', onSelect: () => navigate(href('/groups/' + encodeURIComponent(g.name))) },
            { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => remove([g]) },
          ]}
        />
      ),
    })
  }

  const addButton = admin && (
    <button type="button" className="button primary" onClick={() => setAdding(true)}>
      <Icon name="plus" size="xs" />
      <span>{t('Add group')}</span>
    </button>
  )

  return (
    <div className="page-stack">
      <PageHeader
        title={t('Groups')}
        subtitle={t('Teams of people that access rules and shared vault collections can name at once.')}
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
        onRowClick={g => navigate(href('/groups/' + encodeURIComponent(g.name)) + location.search)}
        activeKey={selected}
        empty={
          <EmptyState icon="users" title={t('No groups yet')} action={addButton}>
            {t('Make a group for each team, so that access to machines and shared credentials can be given to the team rather than to each person.')}
          </EmptyState>
        }
      />
      {adding && (
        <GroupDrawer
          people={people.data?.users}
          onClose={() => setAdding(false)}
          onSaved={async g => {
            setAdding(false)
            await groups.reload()
            navigate(href('/groups/' + encodeURIComponent(g.name)))
          }}
        />
      )}
      {selected && groups.data && (
        open
          ? <GroupDrawer key={open.name} group={open} people={people.data?.users} editable={admin} onClose={close} onDelete={() => remove([open])}
            onSaved={async g => { groups.setData(d => ({ groups: (d?.groups ?? []).map(x => (x.name === g.name ? g : x)) })) }} />
          : <MissingGroup name={selected} onClose={close} />
      )}
      {confirmDialog}
    </div>
  )
}

function MissingGroup({ name, onClose }: { name: string; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Drawer open title={name} onClose={onClose}>
      <EmptyState icon="search" title={t('There is no group called {name}.', { name })}>
        {t('It may have been deleted.')}
      </EmptyState>
    </Drawer>
  )
}

// GroupDrawer makes a group (no group given) or shows and edits one.
function GroupDrawer({ group, people, editable = true, onClose, onSaved, onDelete }: {
  group?: Group
  people?: Person[]
  editable?: boolean
  onClose: () => void
  onSaved: (g: Group) => void | Promise<void>
  onDelete?: () => void
}) {
  const { t, format } = useI18n()
  const [name, setName] = useState(group?.name ?? '')
  const [description, setDescription] = useState(group?.description ?? '')
  const [members, setMembers] = useState<string[]>(group?.members ?? [])
  const [filter, setFilter] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<{ field: 'name' | 'members' | 'form'; text: string } | null>(null)

  useEffect(() => {
    setMembers(group?.members ?? [])
    setDescription(group?.description ?? '')
  }, [group])

  const changed = !group || description.trim() !== (group.description ?? '') || members.join() !== group.members.join()
  const q = filter.trim().toLowerCase()
  const candidates = (people ?? [])
    .filter(p => !p.disabled || members.includes(p.username))
    .filter(p => !q || p.username.includes(q) || p.display_name.toLowerCase().includes(q))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem(null)
    try {
      const saved = group
        ? await api.patch<Group>(`/groups/${encodeURIComponent(group.name)}`, { description, members })
        : await api.post<Group>('/groups', { name: name.trim(), description, members })
      toast(group ? t('Group {name} saved', { name: saved.name }) : t('Group {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      const code = err instanceof ApiError ? err.code : ''
      if (code === 'group.exists') setProblem({ field: 'name', text: t('A group with this name exists already.') })
      else if (code === 'bad_input' && !group) setProblem({ field: 'name', text: t('Use 2 to 64 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit.') })
      else if (code === 'group.member_unknown') setProblem({ field: 'members', text: t('Someone chosen no longer has an account; reload the page.') })
      else setProblem({ field: 'form', text: errorText(err) })
    } finally {
      setBusy(false)
    }
  }

  const title = group ? group.name : t('Add group')
  if (!editable && group) {
    return (
      <Drawer open title={title} subtitle={group.description} onClose={onClose}>
        <Field label={t('Members')}>
          {group.members.length
            ? <span className="tag-list">{group.members.map(m => <Tag key={m} name={m} />)}</span>
            : <span className="muted-text">{t('No members')}</span>}
        </Field>
        <p className="muted-text">{t('Updated {when} by {who}', { when: format.dateTime(group.updated), who: group.updated_by || '–' })}</p>
      </Drawer>
    )
  }

  return (
    <Drawer
      open
      title={title}
      subtitle={group ? t('Updated {when} by {who}', { when: format.dateTime(group.updated), who: group.updated_by || '–' }) : undefined}
      onClose={onClose}
      footer={
        <>
          {group && onDelete && (
            <button type="button" className="button danger drawer-foot-start" onClick={onDelete} disabled={busy}>
              <Icon name="trash" size="xs" />
              <span>{t('Delete group')}</span>
            </button>
          )}
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="group-form" className="button primary" disabled={busy || !changed || (!group && name.trim() === '')}>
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
          <input id="group-description" value={description} maxLength={200} onChange={e => setDescription(e.target.value)} />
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
                          onChange={e => setMembers(m => (e.target.checked ? [...m, p.username].sort() : m.filter(x => x !== p.username)))}
                        />
                        <span className="member-name">
                          <strong>{p.display_name || p.username}</strong>
                          {p.display_name !== p.username && <small>{p.username}</small>}
                        </span>
                        {p.disabled && <Tag name={t('Disabled')} />}
                      </label>
                    </li>
                  ))}
                  {candidates.length === 0 && <li className="muted-text">{t('Nobody matches the search.')}</li>}
                </ul>
              )}
          </div>
        </Field>
        {problem?.field === 'form' && <p className="operation-error" role="alert">{problem.text}</p>}
      </form>
    </Drawer>
  )
}
