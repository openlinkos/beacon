// What a command printed (GET /commands/{seq}/output), for its record's unfolded row and its session's page.
import { useEffect, useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { copyText } from '../../ui'

// CommandOutput is a command's output on the terminal's ground, read a page at a time, under the command itself where
// it is given (command). Without a record to read it from, it says so (none).
export function CommandOutput({ seq, command, none }: { seq?: number; command?: string; none?: string }) {
  const { t } = useI18n()
  const [text, setText] = useState<string>() // undefined until the first page has come
  const [note, setNote] = useState('')
  const [next, setNext] = useState<number | undefined>()
  const [stderr, setStderr] = useState(0)
  const [stream, setStream] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function load(offset: number, which: string) {
    setBusy(true)
    try {
      const out = await api.get<{ output: string; next_offset?: number; note?: string; stderr_chars?: number }>(
        '/commands/' + seq + '/output', { query: { offset, limit: 20000, stream: which } })
      setText(prev => (offset ? prev ?? '' : '') + out.output)
      setNext(out.next_offset)
      setNote(out.note ?? '')
      setError('')
      if (which === '') setStderr(out.stderr_chars ?? 0)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => { if (seq !== undefined) void load(0, '') }, [seq]) // eslint-disable-line react-hooks/exhaustive-deps
  const said = seq === undefined ? none : text === undefined ? !error && t('Loading…') : !text && (note ? t('No output kept') : t('It printed nothing.'))
  return (
    <div className="tl-detail">
      <div className="printout" tabIndex={0} role="group" aria-label={t('Output')}>
        {command !== undefined && <pre className="printout-command">{command}</pre>}
        {command !== undefined && <button type="button" className="icon-btn" aria-label={t('Copy')} title={t('Copy')} onClick={() => void copyText(command, t('Copied'))}><Icon name="copy" size="xs" /></button>}
        {text && <pre>{text}</pre>}
        {said && <p title={note || undefined}>{said}</p>}
      </div>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {(!!next || stderr > 0) && (
        <div className="tl-detail-actions">
          {!!next && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void load(next, stream)}>{t('Show more')}</button>}
          {stderr > 0 && (
            <button type="button" className="button btn-sm" aria-pressed={stream === 'stderr'} disabled={busy}
              onClick={() => { const which = stream === '' ? 'stderr' : ''; setStream(which); void load(0, which) }}>{t('Show stderr')}</button>
          )}
        </div>
      )}
    </div>
  )
}
