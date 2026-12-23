// The day something expires: a server, a domain, a token (the configuration's resources). A location's server of the
// same name bounds it: once that day is over, its probe's results are refused. The date is changed where it is missed,
// on the location and on the alert that it expires. REST: /config/resources (with if_version).
import { useState } from 'react'
import type { FormEvent } from 'react'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Field, Modal, SkeletonRows, toast } from '../../ui'

export type Expiring = { name: string; kind: string; expires: string; note?: string } // expires: YYYY-MM-DD

export type ExpiringList = { version: number; resources?: Expiring[] }

const day = 86_400_000

// isOver reports whether the day a resource expires on has passed, which is counted in UTC, as Beacon does.
export function isOver(r: Expiring, now = Date.now()): boolean {
  return now >= Date.parse(r.expires) + day
}

// useExpired are the locations whose machine has expired, so that their results are refused.
export function useExpired(): Set<string> {
  const list = useResource<ExpiringList>('/config/resources')
  return new Set((list.data?.resources ?? []).filter(r => r.kind === 'vps' && isOver(r)).map(r => r.name))
}

// ExpiryModal asks for a resource's new date, or takes it from the list of what expires.
export function ExpiryModal({ name, onClose, onSaved }: { name: string; onClose: () => void; onSaved: () => unknown }) {
  const { t } = useI18n()
  const list = useResource<ExpiringList>('/config/resources')
  const now = list.data?.resources?.find(r => r.name === name)
  const [date, setDate] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  const value = date || now?.expires || ''

  async function change(write: () => Promise<unknown>, done: string) {
    setBusy(true)
    setProblem('')
    try {
      await write()
      toast(done)
      await Promise.all([refresh('/config/resources'), onSaved()])
      onClose()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const path = '/config/resources/' + encodeURIComponent(name)
  const query = { if_version: list.data?.version }
  const save = (e: FormEvent) => {
    e.preventDefault()
    if (now) void change(() => api.put(path, { ...now, expires: value }, { query }), t('Expiry date of {name} saved', { name }))
  }
  const remove = () => void change(() => api.del(path, { query }), t('Expiry date of {name} removed', { name }))

  return (
    <Modal open title={t('Expiry date of {name}', { name })} onClose={onClose} footer={(
      <>
        {now && <button type="button" className="button dialog-foot-start" onClick={remove} disabled={busy}>{t('Remove date')}</button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="expiry-form" className="button primary" disabled={busy || !now || !value || value === now.expires}>{t('Save')}</button>
      </>
    )}>
      {list.loading ? <SkeletonRows rows={1} /> : (
        <form id="expiry-form" className="ws-form" onSubmit={save}>
          {now
            ? <Field label={t('Expires')} htmlFor="expiry-date" help={t('No more reminders once the date is removed.')}><input id="expiry-date" type="date" required autoFocus value={value} onChange={e => setDate(e.target.value)} /></Field>
            : !list.error && <p>{t('It has no expiry date.')}</p>}
          {(problem || list.error) && <p className="operation-error" role="alert">{problem || errorText(list.error)}</p>}
        </form>
      )}
    </Modal>
  )
}
