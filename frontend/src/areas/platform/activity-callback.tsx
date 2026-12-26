// An agent's activity callback: the address Beacon sends what people and other agents do to, for an agent that
// supervises them (PUT /agents/{name}/callback). The agent's page has it among its settings, with how the last call went; it is
// set in a dialog. Its secret is shown once, when Beacon makes one.
import { useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, say } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { useOpen } from '../../lib/panels'
import { Dialog, Field, Tag, toast, useConfirm, useDraft } from '../../ui'
import { Once, SettingsGroup } from './parts'
import { useSignInAgain } from './twofactor'

export type Callback = { url: string; kinds: string[]; set_by: string; set_at: string; last_at?: string; failed_since?: string; error?: string }
type Test = { ok: boolean; status?: number; error?: string }

const kinds: [string, string][] = [
  ['command', msg('Commands')], ['session', msg('Sessions')], ['file', msg('File transfers')], ['secret', msg('Vault')],
  ['access', msg('Permissions')], ['agent', msg('Agents')], ['sign_in', msg('Sign-in')],
]

// hostOf is where it goes, without the path, which may carry a token.
function hostOf(url: string): string {
  try { return new URL(url).host } catch { return url }
}

// CallbackFact is the callback among the agent's settings; may says whether the reader may set it.
export function CallbackFact({ agent, callback, may, onChanged }: { agent: string; callback?: Callback; may: boolean; onChanged: () => void }) {
  const { t, format } = useI18n()
  const [editing, toggle, close] = useOpen()
  if (!callback && !may) return null
  return (
    <SettingsGroup title={t('Activity callback')}
      actions={may && <button type="button" className="button btn-sm" aria-expanded={!!editing} onClick={() => toggle()}><Icon name="edit" size="xs" /><span>{callback ? t('Edit') : t('Set callback')}</span></button>}>
      <p className="agent-fact tag-list">
        {callback ? <>
          <span>{hostOf(callback.url)}</span>
          {callback.kinds.length < kinds.length && kinds.filter(([k]) => callback.kinds.includes(k)).map(([k, label]) => <Tag key={k} name={t(label)} />)}
          {callback.failed_since && <span className="pill-status danger" title={say(callback.error ?? '')}>{t('Failed')}</span>}
          {!callback.failed_since && callback.last_at && <small className="muted-text" title={format.dateTime(callback.last_at)}>{format.relative(callback.last_at)}</small>}
        </> : <span className="muted-text">{t('Not set')}</span>}
      </p>
      {callback?.failed_since && <p className="operation-error">{t('Failing since')} {format.dateTime(callback.failed_since)} · {say(callback.error ?? '')}</p>}
      {editing && <CallbackDialog agent={agent} callback={callback} onClose={close} onChanged={onChanged} />}
    </SettingsGroup>
  )
}

function CallbackDialog({ agent, callback, onClose, onChanged }: { agent: string; callback?: Callback; onClose: () => void; onChanged: () => void }) {
  const { t } = useI18n()
  const path = '/agents/' + encodeURIComponent(agent) + '/callback'
  const draft = useDraft({ url: callback?.url ?? '', kinds: callback?.kinds ?? kinds.map(([k]) => k) }, 0)
  const { value: form, set } = draft
  const [remake, setRemake] = useState(false)
  const [secret, setSecret] = useState('')
  const [test, setTest] = useState<Test | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  const again = useSignInAgain('callback')

  async function act(does: () => Promise<unknown>) {
    setBusy(true)
    setError('')
    setTest(null)
    try {
      await again.run(does)
    } catch (err) {
      setError(again.problem(err))
    } finally {
      setBusy(false)
    }
  }
  const save = (e: FormEvent) => {
    e.preventDefault()
    void act(async () => {
      const out = await api.put<{ secret?: string }>(path, { url: form.url.trim(), kinds: form.kinds, new_secret: remake || undefined })
      toast(t('Saved'))
      onChanged()
      if (out.secret) setSecret(out.secret)
      else onClose()
    })
  }
  const send = () => act(async () => setTest(await api.post<Test>(path + '/test')))
  const remove = () => confirm({
    title: t('Remove the activity callback?'), consequence: t('{name} is told of nothing from now on.', { name: agent }), confirmLabel: t('Remove callback'),
    run: async () => { await api.del(path); toast(t('Callback removed')); onChanged(); onClose() },
  })

  const outcome = test && (
    <p className={test.ok ? 'callout' : 'operation-error'} role="status">
      {test.ok ? t('The receiver answered HTTP {status}.', { status: test.status ?? 0 }) : t('Test failed: {error}', { error: say(test.error ?? '') })}
    </p>
  )
  const testButton = <button type="button" className="button dialog-foot-start" disabled={busy || !secret && (draft.changed || remake)} onClick={() => void send()}>{t('Send a test')}</button>
  if (secret) {
    return (
      <Dialog title={t('Activity callback')} onClose={onClose} footer={<>{testButton}<button type="button" className="button primary" onClick={onClose}>{t('Done')}</button></>}>
        <div className="admin-form">
          {error && <p className="operation-error" role="alert">{error}</p>}
          {outcome}
          <Field label={t('Signing secret')}><Once note={t('Shown only now. The receiver checks each call with it.')} value={secret} /></Field>
          {again.fields}
        </div>
      </Dialog>
    )
  }
  return (
    <Dialog title={t('Activity callback')} onClose={onClose}
      footer={<>
        {callback && testButton}
        {callback && <button type="button" className="button danger" disabled={busy} onClick={remove}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="callback-form" className="button primary" disabled={busy || !form.url.trim() || !form.kinds.length || !!callback && !draft.changed && !remake && !again.fields}>{t('Save')}</button>
      </>}>
      <form id="callback-form" className="admin-form" onSubmit={save}>
        {error && <p className="operation-error" role="alert">{error}</p>}
        {outcome}
        <Field label={t('URL')} htmlFor="callback-url">
          <input id="callback-url" type="url" required autoFocus={!callback} spellCheck={false} placeholder="https://agent.example.com/beacon" value={form.url} onChange={e => set({ url: e.target.value })} />
        </Field>
        <Field label={t('Content')} help={t('Only what the agent may read is sent.')}>
          <div className="choice-list">
            {kinds.map(([k, label]) => (
              <label key={k} className="choice">
                <input type="checkbox" checked={form.kinds.includes(k)} onChange={e => set({ kinds: kinds.map(([x]) => x).filter(x => (x === k ? e.target.checked : form.kinds.includes(x))) })} />
                <span>{t(label)}</span>
              </label>
            ))}
          </div>
        </Field>
        {callback && <label className="choice"><input type="checkbox" checked={remake} onChange={e => setRemake(e.target.checked)} /><span>{t('Make a new signing secret')}</span></label>}
        {again.fields}
      </form>
      {confirmDialog}
    </Dialog>
  )
}
