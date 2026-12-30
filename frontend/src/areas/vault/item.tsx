// The open item: one dialog over the list, as in Bitwarden's web vault. It shows the item with copy, show, the TOTP
// code counting down, who can see it and what was done with it; Edit turns the same dialog into the item's form,
// Clone into the copy's, and New item opens it with an empty one. What was typed and not saved is asked about
// before it goes (ui/Modal.tsx).
import { useEffect, useMemo, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { leave } from '../../lib/panels'
import { useCalled, useMe } from '../../lib/session'
import { Dialog, Fold, Menu, SkeletonRows, Who, copyText, hueOf, toast, useConfirm } from '../../ui'
import { placeName } from '../platform/entries'
import { useEntryWords, useWords } from '../platform/entry-words'
import { AttachmentsSection, useAttachmentUploads } from './attachments'
import { CollectionsDialog, FolderDialog, useBulk } from './bulk'
import { CloneForm } from './clone'
import { ItemForm } from './editor'
import { GrantsPanel } from './grants'
import { UsedBy } from './link'
import { ColouredPassword, TypeMark, canEdit, canManage, canSeeSecrets, hostOf, permissionLabels, typeOf, useFirstClick, useManagesVault, usePassword } from './shared'
import type { Collection, Folder, Item, ItemType, Passkey, TOTPCode } from './shared'

type Activity = { time: string; actor: string; via: string; action: string; detail?: string; reason?: string; machine?: string }

// vaultActionWords names what was done to an item, as its activity and the operation log say it.
export const vaultActionWords: Record<string, string> = {
  'vault.item.create': msg('Item created'),
  'vault.item.update': msg('Item changed'),
  'vault.item.trash': msg('Moved to the trash'),
  'vault.item.restore': msg('Restored'),
  'vault.item.archive': msg('Archived'),
  'vault.item.unarchive': msg('Taken out of the archive'),
  'vault.item.clone': msg('Cloned'),
  'vault.item.reveal': msg('Revealed'),
  'vault.item.copy': msg('Copied'),
  'vault.item.fill': msg('Login filled in'),
  'vault.item.read': msg('Secrets read'),
  'vault.item.use': msg('Secret used'),
  'vault.item.request': msg('Request sent without the secret'),
  'vault.item.lend': msg('Secret given to a program'),
  'vault.item.use_result': msg('Request ended'),
  'vault.item.use_reflected': msg('Answer held the secret'),
  'vault.item.link': msg('Item linked'),
  'vault.item.unlink': msg('Item unlinked'),
  'vault.item.push': msg('Value pushed'),
  'vault.item.push_result': msg('Push result'),
  'vault.item.totp': msg('TOTP code shown'),
  'vault.item.takeover': msg('Taken over through emergency access'),
  'vault.item.use_resumed': msg('Use resumed'),
  'vault.attachment.upload': msg('File attached'),
  'vault.attachment.download': msg('File downloaded'),
  'vault.attachment.delete': msg('File deleted'),
  'vault.passkey.create': msg('Passkey saved'),
  'vault.passkey.sign': msg('Signed in with the passkey'),
  'vault.passkey.delete': msg('Passkey deleted'),
}

// FormState is what the dialog's foot needs to know of the form in it.
export type FormState = { ready: boolean; busy: boolean }

// ItemDialog is the item of this id, or without one a new item of a type. listed is the item as the list has it: a
// newer revision, after a change elsewhere, reads it again. borrowed: someone else's personal item, seen through
// emergency access: read only, without the owner's folders, favourites and sharing.
export function ItemDialog({ id, type = 'login', defaults = {}, listed, folders, collections, onClose, onChanged, onOpen, borrowed = false }: {
  id?: string
  type?: ItemType
  defaults?: { folder_id?: string; collection_id?: string }
  listed?: Item
  folders: Folder[]
  collections: Collection[]
  onClose: () => void
  onChanged: () => void
  onOpen?: (id: string) => void // shows the item just made in this one's place
  borrowed?: boolean
}) {
  const { t, format } = useI18n()
  const called = useCalled()
  const me = useMe()
  const manages = useManagesVault()
  const detail = useResource<Item>(id ? '/vault/items/' + encodeURIComponent(id) : null)
  const [mode, setMode] = useState<'view' | 'edit' | 'clone'>('view')
  const [form, setForm] = useState<FormState>({ ready: false, busy: false })
  const [revealed, setRevealed] = useState<Item | null>(null)
  const [shown, setShown] = useState<Record<string, boolean>>({})
  const [unlock, passwordDialog] = usePassword()
  const [confirm, confirmDialog] = useConfirm()
  const [filing, setFiling] = useState<'' | 'folder' | 'collections'>('')
  const [test, setTest] = useState('')
  const changed = () => { void detail.reload(); onChanged() }
  const [bulk, bulkProblems] = useBulk(changed)
  const words = useWords()
  const root = useFirstClick((id ?? 'new') + mode)
  const item = detail.data
  const attachable = !!item && !borrowed && !item.deleted_at && canEdit(item.permission)
  const files = useAttachmentUploads(id ?? '', attachable, changed)

  useEffect(() => { setMode('view'); setTest('') }, [id])
  useEffect(() => { setRevealed(null); setShown({}) }, [id, item?.revision])
  useEffect(() => {
    if (listed && item && listed.revision > item.revision) void detail.reload()
  }, [listed?.revision]) // eslint-disable-line react-hooks/exhaustive-deps

  const foot = (formID: string, label: string, back: () => void) => (
    <>
      <button type="button" className="button" onClick={back} disabled={form.busy}>{t('Cancel')}</button>
      <button type="submit" form={formID} className="button primary" disabled={form.busy || !form.ready}>{label}</button>
    </>
  )
  const view = () => leave(() => setMode('view'))
  const editable = collections.filter(c => canEdit(c.permission))

  if (!id) {
    return (
      <Dialog title={t('New item')} onClose={onClose} footer={foot('vault-item-form', t('Add item'), () => leave(onClose))}>
        <div className="vault-item" ref={root}>
          <ItemForm type={type} folders={folders} collections={editable} defaults={defaults} onState={setForm}
            onSaved={made => { onChanged(); onOpen?.(made.id) }} />
        </div>
      </Dialog>
    )
  }
  if (!item) {
    return (
      <Dialog title={listed ? <Title item={listed} /> : detail.loading ? '' : t('This item is not here')} onClose={onClose}>
        <div className="vault-item" ref={root}>
          {detail.loading ? <SkeletonRows rows={6} /> : <p className="operation-error">{errorText(detail.error)}</p>}
        </div>
      </Dialog>
    )
  }
  if (mode === 'edit') {
    return (
      <Dialog title={t('Edit {name}', { name: item.name })} onClose={onClose} footer={foot('vault-item-form', t('Save'), view)}>
        <div className="vault-item" ref={root}>
          <ItemForm item={item} folders={folders} collections={editable} defaults={{}} onState={setForm}
            onSaved={async () => { await detail.reload(); onChanged(); setMode('view') }} />
        </div>
      </Dialog>
    )
  }
  if (mode === 'clone') {
    return (
      <Dialog title={t('Clone {name}', { name: item.name })} onClose={onClose} footer={foot('vault-clone-form', t('Clone'), view)}>
        <div className="vault-item" ref={root}>
          <CloneForm item={item} folders={folders} collections={editable} onState={setForm} onCloned={made => { onChanged(); onOpen?.(made.id) }} />
        </div>
      </Dialog>
    )
  }

  const secrets = canSeeSecrets(item.permission)
  const trashed = !!item.deleted_at
  const own = !borrowed && !trashed // what the person does with it for themselves
  const mayEdit = canEdit(item.permission) && !borrowed
  const manageable = canManage(item.permission) && !borrowed

  async function reveal(field: string, purpose: 'view' | 'copy'): Promise<Item | null> {
    // what is shown already answers for the item's other fields, unless it asks for the password each time
    if (purpose === 'view' && revealed && !item!.reprompt) return revealed
    try {
      const out = await unlock(password => api.post<Item>(`/vault/items/${item!.id}/reveal`, { field, purpose, password }), item!.reprompt)
      if (out && purpose === 'view') setRevealed(out)
      return out
    } catch (err) {
      toast(errorText(err), 'danger')
      return null
    }
  }

  // toggle shows a secret or hides it; with none left to show, what was revealed is forgotten.
  async function toggle(key: string, field: string) {
    if (shown[key]) {
      const left = { ...shown, [key]: false }
      setShown(left)
      if (!Object.values(left).some(Boolean)) setRevealed(null)
      return
    }
    if (await reveal(field, 'view')) setShown(s => ({ ...s, [key]: true }))
  }

  async function copySecret(field: string, pick: (i: Item) => string | undefined) {
    const out = await reveal(field, 'copy')
    const value = out && pick(out)
    if (value) await copyText(value, t('Copied for 30 seconds'), true)
  }

  const favourite = async () => {
    try {
      await api.patch(`/vault/items/${item.id}`, { favourite: !item.favourite })
      await detail.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  // archive puts the item in the person's archive or takes it out: it leaves the list it was opened
  // from, as in Bitwarden.
  const archive = async (archived: boolean) => {
    try {
      await api.patch(`/vault/items/${item.id}`, { archived })
      toast(archived ? t('Archived') : t('Taken out of the archive'))
      onChanged()
      onClose()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const trash = () => {
    if (item.links?.length) {
      const names = item.links.map(l => placeName(l.kind, l.name, words))
      return toast(t('Used by {places}. Unlink it first.', { places: names.slice(0, 3).join(t(', ')) + (names.length > 3 ? ' …' : '') }), 'danger')
    }
    confirm({
      title: t('Move {name} to the trash?', { name: item.name }),
      consequence: t('Agents that cannot edit it lose it at once. It is deleted for good after 30 days.'),
      confirmLabel: t('Move to trash'),
      run: async () => {
        await api.del(`/vault/items/${item.id}`)
        toast(t('Moved to the trash'))
        onChanged()
        onClose() // the item has left the list it was opened from, as in Bitwarden
      },
    })
  }
  const deletePasskey = (k: Passkey) => confirm({
    title: t('Delete the passkey for {site}?', { site: k.rp_id }),
    consequence: t('Nobody can sign in to {site} with it any more. Remove it at the site too.', { site: k.rp_id }),
    confirmLabel: t('Delete passkey'),
    run: async () => {
      await api.del(`/vault/items/${item.id}/passkeys/${encodeURIComponent(k.credential_id)}`)
      toast(t('Passkey deleted'))
      await detail.reload()
      onChanged()
    },
  })
  const restore = async () => {
    try {
      await api.post(`/vault/items/${item.id}/restore`)
      toast(t('Restored'))
      onChanged()
      onClose()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const resumeUse = async () => {
    try {
      await api.post(`/vault/items/${item.id}/use/resume`)
      toast(t('Use resumed'))
      await detail.reload()
      onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const purge = () => confirm({
    title: t('Delete {name} for good?', { name: item.name }),
    consequence: t('It cannot be brought back, and its agents\' grants go with it.'),
    confirmLabel: t('Delete for good'),
    run: async () => {
      await api.post(`/vault/items/${item.id}/purge`)
      toast(t('Deleted for good'))
      onChanged()
      onClose()
    },
  })

  const sendTest = async () => {
    setTest(t('Sending…'))
    try {
      const out = await api.post<{ status: number }>(`/vault/items/${item.id}/use`)
      setTest(t('The service answered HTTP {status}', { status: out.status }))
    } catch (err) {
      setTest(errorText(err))
    }
  }

  const r = revealed ?? item
  const holds = (field: string) => !item.summary.empty_secrets?.includes(field)
  const secretRow = (key: string, label: string, field: string, value: (i: Item) => string | undefined, present: boolean) => present && (
    <Row label={label} key={key}>
      <span className="vault-value mono" data-shown={shown[key] ? 'true' : undefined}>{!shown[key] ? '••••••••••' : key === 'password' ? <ColouredPassword value={value(r) ?? ''} /> : value(r) ?? ''}</span>
      {secrets && !trashed && (
        <span className="vault-value-actions">
          <IconButton icon={shown[key] ? 'eye-off' : 'eye'} label={shown[key] ? t('Hide') : t('Show')} onClick={() => void toggle(key, field)} />
          <IconButton icon="copy" label={t('Copy {what}', { what: label })} onClick={() => void copySecret(field, value)} />
        </span>
      )}
    </Row>
  )
  const plainRow = (label: string, value?: string, copy = true, mono = false) => value ? (
    <Row label={label} key={label}>
      <span className={mono ? 'vault-value mono' : 'vault-value'}>{value}</span>
      {copy && <span className="vault-value-actions"><IconButton icon="copy" label={t('Copy {what}', { what: label })} onClick={() => void copyText(value, t('Copied'))} /></span>}
    </Row>
  ) : null

  const inCollections = collections.filter(c => item.collection_ids.includes(c.id))
  const folder = folders.find(f => f.id === item.folder_id)
  const menu = [
    ...(own && folders.length > 0 ? [{ label: t('Move to folder'), icon: 'folder', onSelect: () => setFiling('folder') }] : []),
    ...(own && mayEdit && editable.length > 0 ? [{ label: t('Assign to collections'), icon: 'layers', onSelect: () => setFiling('collections') }] : []),
    ...(own && onOpen ? [{ label: t('Clone'), icon: 'copy', onSelect: () => setMode('clone') }] : []),
    ...(own ? [{ label: item.archived_at ? t('Unarchive') : t('Archive'), icon: 'archive', onSelect: () => void archive(!item.archived_at) }] : []),
    ...(own && mayEdit ? [{ label: t('Move to trash'), icon: 'trash', danger: true, onSelect: trash }] : []),
    ...(manageable && trashed ? [{ label: t('Delete for good'), icon: 'trash', danger: true, onSelect: purge }] : []),
  ]
  const star = item.favourite ? t('Remove from favourites') : t('Add to favourites')
  return (
    <Dialog title={<Title item={item} />} onClose={onClose}
      subtitle={(
        <span className="vault-item-facts">
          <span>{t(typeOf(item.type).label)}</span>
          {item.owner
            ? <span><Icon name={borrowed ? 'life-buoy' : 'user'} size="xs" />{borrowed ? item.owner : t('My vault')}</span>
            : inCollections.map(c => <span key={c.id}><Icon name="layers" size="xs" />{c.name}</span>)}
          {folder && <span><Icon name="folder" size="xs" />{folder.name}</span>}
          {item.permission && item.permission !== 'manage' && !borrowed && <span><Icon name="lock" size="xs" />{t(permissionLabels[item.permission])}</span>}
          {item.reprompt && <span><Icon name="shield" size="xs" />{t('Asks for the password')}</span>}
          {item.archived_at && !trashed && <span className="pill-status neutral">{t('Archived')}</span>}
          {trashed && <span className="pill-status neutral">{t('In the trash')}</span>}
        </span>
      )}
      actions={(
        <>
          {own && manageable && item.use_suspended_at && <button type="button" className="button" onClick={() => void resumeUse()}><Icon name="play" size="xs" /><span>{t('Resume use')}</span></button>}
          {own && (
            <button type="button" className="icon-button" onClick={() => void favourite()} aria-pressed={item.favourite} aria-label={star} title={star}>
              <Icon name="star" size="sm" className={item.favourite ? 'vault-star' : ''} />
            </button>
          )}
          {menu.length > 0 && <Menu label={t('More actions')} items={menu} />}
          {own && mayEdit && <button type="button" className="button" onClick={() => setMode('edit')}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
          {mayEdit && trashed && <button type="button" className="button" onClick={() => void restore()}><Icon name="refresh-cw" size="xs" /><span>{t('Restore')}</span></button>}
        </>
      )}>
      <div className="vault-item" ref={root} data-dragging={files.dragging ? 'true' : undefined} {...files.drop}>
        {files.dragging && (
          <div className="vault-drop" aria-hidden="true">
            <Icon name="upload" size="lg" />
            <span>{t('Drop to attach to {name}', { name: item.name })}</span>
          </div>
        )}

        {item.type === 'login' && item.login && (
          <Part>
            {plainRow(t('Username'), item.login.username)}
            {secretRow('password', t('Password'), 'password', i => i.login?.password, !!item.summary.has_password)}
            {item.summary.has_totp && secrets && !trashed && <TOTPRow item={item} unlock={unlock} />}
            {(item.login.passkeys ?? []).map(k => (
              <Row key={'passkey' + k.credential_id} label={t('Passkey')}>
                <span className="vault-value vault-passkey">
                  <span>{[k.rp_id, k.user_name || k.user_display_name].filter(Boolean).join(' · ')}</span>
                  <small>{t('Created {date}', { date: format.date(k.created) })}</small>
                </span>
                {mayEdit && !trashed && (
                  <span className="vault-value-actions">
                    <IconButton icon="trash" label={t('Delete the passkey for {site}', { site: k.rp_id })} onClick={() => deletePasskey(k)} />
                  </span>
                )}
              </Row>
            ))}
            {(item.login.uris ?? []).map((u, i) => (
              <Row key={'uri' + i} label={t('Website')}>
                <span className="vault-value">{u.uri}</span>
                <span className="vault-value-actions">
                  {/^https?:\/\//i.test(u.uri) && (
                    <a className="icon-button" href={u.uri} target="_blank" rel="noopener noreferrer" title={t('Open')} aria-label={t('Open {site}', { site: hostOf(u.uri) })}>
                      <Icon name="external-link" size="xs" />
                    </a>
                  )}
                  <IconButton icon="copy" label={t('Copy {what}', { what: u.uri })} onClick={() => void copyText(u.uri, t('Copied'))} />
                </span>
              </Row>
            ))}
          </Part>
        )}
        {item.type === 'card' && item.card && (
          <Part>
            {plainRow(t('Cardholder'), item.card.cardholder_name)}
            {plainRow(t('Brand'), item.card.brand, false)}
            {secretRow('number', t('Number'), 'number', i => i.card?.number, !!item.summary.card_last4)}
            {plainRow(t('Expires'), [item.card.exp_month, item.card.exp_year].filter(Boolean).join(' / '), false)}
            {secretRow('code', t('Security code'), 'code', i => i.card?.code, holds('code'))}
          </Part>
        )}
        {item.type === 'identity' && item.identity && (
          <Part>
            {plainRow(t('Name'), [item.identity.title, item.identity.first_name, item.identity.middle_name, item.identity.last_name].filter(Boolean).join(' '))}
            {plainRow(t('Username'), item.identity.username)}
            {plainRow(t('Company'), item.identity.company)}
            {plainRow(t('Email'), item.identity.email)}
            {plainRow(t('Phone'), item.identity.phone)}
            {plainRow(t('Address'), [item.identity.address1, item.identity.address2, item.identity.address3,
              [item.identity.postal_code, item.identity.city].filter(Boolean).join(' '), item.identity.state, item.identity.country].filter(Boolean).join(', '))}
            {secretRow('ssn', t('Social security number'), 'ssn', i => i.identity?.ssn, holds('ssn'))}
            {secretRow('passport', t('Passport number'), 'passport_number', i => i.identity?.passport_number, holds('passport_number'))}
            {secretRow('licence', t('Licence number'), 'license_number', i => i.identity?.license_number, holds('license_number'))}
          </Part>
        )}
        {item.type === 'ssh_key' && item.ssh_key && (
          <Part>
            {plainRow(t('Public key'), item.ssh_key.public_key, true, true)}
            {plainRow(t('Fingerprint'), item.ssh_key.fingerprint, true, true)}
            {secretRow('private', t('Private key'), 'private_key', i => i.ssh_key?.private_key, true)}
          </Part>
        )}
        {item.type === 'api' && item.api && (
          <Part>
            {plainRow(t('Endpoint'), item.api.endpoint, true, true)}
            {plainRow(t('Method'), [item.api.method || 'GET', ...(item.api.methods ?? [])].join(', '), false)}
            {plainRow(t('Header'), item.api.header_name || 'Authorization: Bearer', false, true)}
            {secretRow('secret', t('Secret'), 'secret', i => i.api?.secret, !!item.summary.has_password)}
            {item.api.endpoint && !trashed && (
              <Row label={t('Test')}>
                <span className="vault-value">{test}</span>
                <span className="vault-value-actions"><button type="button" className="button btn-sm" onClick={() => void sendTest()}>{t('Send a test')}</button></span>
              </Row>
            )}
          </Part>
        )}
        {(item.fields ?? []).length > 0 && (
          <Part title={t('Custom fields')}>
            {(item.fields ?? []).map((f, i) => f.type === 'hidden'
              ? secretRow('field' + i, f.name, f.name, x => x.fields?.[i]?.value, true)
              : plainRow(f.name, f.type === 'boolean' ? (f.value === 'true' ? t('Yes') : t('No'))
                : f.type === 'linked' ? (f.value === 'password' ? t('Linked to the password') : t('Linked to the username')) : f.value, f.type === 'text'))}
          </Part>
        )}
        {item.notes && <section className="vault-part"><header><h3>{t('Notes')}</h3></header><p className="vault-note">{item.notes}</p></section>}

        {(item.links ?? []).length > 0 && <UsedBy links={item.links!} edit={mayEdit} onChanged={changed} />}

        <AttachmentsSection item={item} canUpload={attachable} canDownload={secrets} canDelete={attachable} uploads={files.uploads}
          onAdd={list => void files.add(list)} onDismiss={files.dismiss} onChanged={changed} unlock={unlock} />

        <div>
          {!borrowed && (
            <Fold title={t('Access')}>
              {item.owner
                ? <Who name={item.owner}>{item.owner === me.username && <small className="muted-text"> · {t('Only you')}</small>}</Who>
                : inCollections.map(c => (
                  <div key={c.id}>
                    {inCollections.length > 1 && <h3>{c.name}</h3>}
                    <ul className="vault-access" aria-label={c.name}>
                      {manages && <li><GroupName name={t('Vault admins')} icon="shield" /><span>{t(permissionLabels.manage)}</span></li>}
                      {c.members.map(m => <li key={m.kind + m.name}>{m.kind === 'group' ? <GroupName name={m.name} /> : <Who name={m.name} />}<span>{t(permissionLabels[m.permission])}</span></li>)}
                    </ul>
                  </div>
                ))}
              <h3>{t('Agents')}</h3>
              <GrantsPanel target={{ item_id: item.id }} manage={manageable && !trashed} />
            </Fold>
          )}
          {(item.password_history_count ?? 0) > 0 && secrets && (
            <Fold title={t('Password history')} count={item.password_history_count} open={!!shown.history && !!revealed?.password_history} onToggle={() => void toggle('history', 'password_history')}>
              <ul className="vault-history">
                {(revealed?.password_history ?? []).map((h, i) => (
                  <li key={i}><span className="mono"><ColouredPassword value={h.password} /></span><small className="muted-text">{t('Replaced {when}', { when: format.dateTime(h.last_used) })}</small></li>
                ))}
              </ul>
            </Fold>
          )}
          <Fold title={t('Activity')}><ItemHistory id={item.id} /></Fold>
        </div>

        <p className="vault-item-meta">
          <span>{t('Created {when} by {who}', { when: format.dateTime(item.created_at), who: called(item.created_by) || '–' })}</span>
          <span>{t('Changed {when} by {who}', { when: format.dateTime(item.updated_at), who: called(item.updated_by) || '–' })}</span>
          {item.password_changed_at && <span>{t('Password changed {when}', { when: format.dateTime(item.password_changed_at) })}</span>}
          {item.deleted_at && <span>{t('Moved to the trash {when} by {who}', { when: format.dateTime(item.deleted_at), who: called(item.deleted_by) || '–' })}</span>}
        </p>
      </div>
      {filing === 'folder' && (
        <FolderDialog count={1} folders={folders} onClose={() => setFiling('')}
          onMove={async to => {
            const name = folders.find(f => f.id === to)?.name ?? ''
            await bulk('folder', [item], () => to ? t('Moved to {folder}', { folder: name }) : t('Taken out of its folder'), { folder_id: to })
            setFiling('')
          }} />
      )}
      {filing === 'collections' && (
        <CollectionsDialog items={[item]} collections={collections} onClose={() => setFiling('')}
          onSave={(add, remove) => bulk('collections', [item], () => t('Collections saved'), { add_collection_ids: add, remove_collection_ids: remove })} />
      )}
      {bulkProblems}
      {passwordDialog}
      {confirmDialog}
    </Dialog>
  )
}

// Title is the item's name beside its type's mark, which stands before both the name and the facts under it.
function Title({ item }: { item: Item }) {
  return <span className="vault-item-title"><TypeMark type={item.type} size="lg" />{item.name}</span>
}

// Part is some of the item's fields, a line between two.
function Part({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="vault-part">
      {title && <header><h3>{title}</h3></header>}
      <div className="vault-fields">{children}</div>
    </section>
  )
}

// GroupName is a user group where people stand beside it (ui's Who).
export function GroupName({ name, icon = 'group' }: { name: string; icon?: string }) {
  return (
    <span className="who">
      <span className="avatar" style={{ '--hue': hueOf(name) } as CSSProperties} aria-hidden="true"><Icon name={icon} size="xs" /></span>
      <span className="who-name">{name}</span>
    </span>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="vault-field">
      <span className="vault-field-name">{label}</span>
      {children}
    </div>
  )
}

function IconButton({ icon, label, onClick }: { icon: string; label: string; onClick: () => void }) {
  return (
    <button type="button" className="icon-button" onClick={onClick} title={label} aria-label={label}>
      <Icon name={icon} size="xs" />
    </button>
  )
}

// TOTPRow shows the current code with the seconds it still holds, once asked, and hides it again. When it
// runs out the next one takes its place; an item that asks for the password each time hides it instead.
function TOTPRow({ item, unlock }: { item: Item; unlock: <T>(call: (password?: string) => Promise<T>, reprompt?: boolean) => Promise<T | null> }) {
  const { t } = useI18n()
  const [code, setCode] = useState<{ totp: TOTPCode; at: number } | null>(null)
  const [now, setNow] = useState(Date.now())

  const read = async () => {
    try {
      return await unlock(password => api.post<TOTPCode>(`/vault/items/${item.id}/totp`, password ? { password } : undefined), item.reprompt)
    } catch (err) {
      toast(errorText(err), 'danger')
      return null
    }
  }
  const show = async () => {
    const out = await read()
    if (!out) return
    setNow(Date.now())
    setCode({ totp: out, at: Date.now() })
  }
  const copy = async () => {
    const value = code?.totp.code ?? (await read())?.code
    if (value) await copyText(value, t('Code copied'), true)
  }

  useEffect(() => {
    if (!code) return
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [code])

  const left = code ? code.totp.remaining - Math.floor((now - code.at) / 1000) : 0
  useEffect(() => {
    if (!code || left > 0) return
    if (item.reprompt) setCode(null)
    else void show()
  }, [left <= 0]) // eslint-disable-line react-hooks/exhaustive-deps

  const c = code?.totp.code ?? ''
  const split = c.length === 6 ? c.slice(0, 3) + ' ' + c.slice(3) : c
  return (
    <Row label={t('Verification code (TOTP)')}>
      <span className="vault-value mono" data-code={code ? 'true' : undefined}>{code ? split : '••• •••'}</span>
      <span className="vault-value-actions">
        {code && (
          <span className="vault-countdown" data-low={left <= 5 || undefined} title={t('{count} seconds left', { count: Math.max(0, left) })}>
            <svg viewBox="0 0 36 36" aria-hidden="true">
              <circle cx="18" cy="18" r="15" />
              <circle cx="18" cy="18" r="15" strokeDasharray={`${(Math.max(0, left) / code.totp.period * 94.2).toFixed(1)} 94.2`} />
            </svg>
            <span>{Math.max(0, left)}</span>
          </span>
        )}
        <IconButton icon={code ? 'eye-off' : 'eye'} label={code ? t('Hide') : t('Show')} onClick={() => (code ? setCode(null) : void show())} />
        <IconButton icon="copy" label={t('Copy the code')} onClick={() => void copy()} />
      </span>
    </Row>
  )
}

function ItemHistory({ id }: { id: string }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const history = useResource<{ activity: Activity[] }>(`/vault/items/${encodeURIComponent(id)}/history`)
  const list = useMemo(() => history.data?.activity ?? [], [history.data])
  const words = useEntryWords()
  return (
    <>
      {history.loading && <SkeletonRows rows={2} />}
      {history.error && <p className="operation-error">{errorText(history.error)}</p>}
      <ul className="vault-activity">
        {list.map((a, i) => {
          const { detail } = words({ seq: 0, target: id, ...a })
          const used = a.action === 'vault.item.use' && !!a.machine // for a command or a file there: the detail says it all
          return (
            <li key={i}>
              <time dateTime={a.time} title={format.dateTime(a.time)}>{format.relative(a.time)}</time>
              <span><strong>{called(a.actor)}</strong> {used ? detail : vaultActionWords[a.action] ? t(vaultActionWords[a.action]) : a.action}</span>
              {!used && detail && <small className="muted-text">{detail}</small>}
              {a.reason && a.reason !== detail && <small className="muted-text">{t('why: {reason}', { reason: a.reason })}</small>}
            </li>
          )
        })}
      </ul>
    </>
  )
}
