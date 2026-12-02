// Importing machines from a CSV file: choose or paste the file, see every row checked as adding the
// machine would check it, problems first, then import the rows without problems. Beacon pins each
// machine's host key as it adds it; each machine added says what remains to do on it.
import { useMemo, useRef, useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { Drawer, Field, Tag, copyText, toast } from '../../ui'
import type { MachineAccount, MachineGroup } from './types'

type ImportRow = {
  line: number
  name: string
  address: string
  accounts?: MachineAccount[]
  groups?: string[]
  labels?: Record<string, string>
  note?: string
  state: 'ready' | 'problem' | 'added' | 'failed'
  problems?: string[]
  error?: string
  code?: string
  setup?: string
  connector?: { script: string; host_key_pending?: boolean }
  host_key_fingerprint?: string
}

type ImportResult = { committed: boolean; rows: ImportRow[]; ready: number; problems: number; added: number; failed: number }

const example = `name,address,accounts,groups,labels,note
web-1,192.0.2.10,beacon;deploy:Deploys the site,Production / Web,env=prod;role=web,Serves www.example.com
nat-1,connector,beacon,Staging,env=staging,Behind NAT`

// chunk is how many machines one request imports: each may wait 15 seconds for its host keys.
const chunk = 40

const stateOrder: Record<string, number> = { problem: 0, failed: 1, ready: 2, added: 3 }

export function ImportMachines({ groups, onClose, onDone }: { groups: MachineGroup[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const [text, setText] = useState('')
  const [rows, setRows] = useState<ImportRow[] | null>(null)
  const [busy, setBusy] = useState(false)
  const [progress, setProgress] = useState<{ done: number; of: number } | null>(null)
  const [error, setError] = useState('')
  const file = useRef<HTMLInputElement>(null)
  const paths = useMemo(() => new Map(groups.map(g => [g.id, g.path])), [groups])

  const sorted = useMemo(() => [...(rows ?? [])].sort((a, b) => (stateOrder[a.state] - stateOrder[b.state]) || a.line - b.line), [rows])
  const count = (s: ImportRow['state']) => (rows ?? []).filter(r => r.state === s).length
  const ready = count('ready')

  async function check(csv: string) {
    setBusy(true)
    setError('')
    try {
      const res = await api.post<ImportResult>('/machines/import', { csv })
      setRows(res.rows)
    } catch (err) {
      setError(errorText(err))
      setRows(null)
    } finally {
      setBusy(false)
    }
  }

  async function commit() {
    if (!rows) return
    const todo = rows.filter(r => r.state === 'ready')
    setBusy(true)
    setError('')
    setProgress({ done: 0, of: todo.length })
    let current = rows
    try {
      for (let i = 0; i < todo.length; i += chunk) {
        const part = todo.slice(i, i + chunk).map(r => ({ line: r.line, name: r.name, address: r.address, accounts: r.accounts, groups: r.groups, labels: r.labels, note: r.note }))
        const res = await api.post<ImportResult>('/machines/import', { rows: part }, { query: { commit: 'true' } })
        const byLine = new Map(res.rows.map(r => [r.line, r]))
        current = current.map(r => byLine.get(r.line) ?? r)
        setRows(current)
        setProgress({ done: Math.min(i + chunk, todo.length), of: todo.length })
      }
      const added = current.filter(r => r.state === 'added').length
      toast(t('{count} machines imported', { count: added }))
      onDone()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
      setProgress(null)
    }
  }

  async function read(f: File) {
    const content = await f.text()
    setText(content)
    await check(content)
  }

  const stateText: Record<string, string> = { ready: t('Ready'), problem: t('Has a problem'), added: t('Added'), failed: t('Failed') }
  const stateTone: Record<string, string> = { ready: 'info', problem: 'danger', added: 'success', failed: 'danger' }
  const done = rows !== null && rows.some(r => r.state === 'added' || r.state === 'failed')

  return (
    <Drawer open wide title={t('Import machines')} subtitle={t('From a CSV file: every row is checked as adding the machine would check it before anything is added.')} onClose={onClose}
      footer={<>
        <button type="button" className={'button' + (done ? ' primary' : '')} onClick={onClose} disabled={busy}>{done ? t('Close') : t('Cancel')}</button>
        {done ? null : rows === null
          ? <button type="button" className="button primary" onClick={() => void check(text)} disabled={busy || !text.trim()}><Icon name="check" size="xs" /><span>{t('Check the file')}</span></button>
          : <button type="button" className="button primary" onClick={() => void commit()} disabled={busy || ready === 0}>
            <Icon name="upload" size="xs" /><span>{t('Import {count} machines', { count: ready })}</span>
          </button>}
      </>}>
      {rows === null && (
        <div className="ws-form">
          <p className="muted-text">{t('A header row names the columns: name and address, and accounts, groups, labels and note when you want them. Separate several accounts, groups or labels in a cell with semicolons; give a group by its path or name; write connector as the address of a machine behind NAT.')}</p>
          <pre className="mono-block">{example}</pre>
          <div className="row-editor-row">
            <button type="button" className="button btn-sm" onClick={() => file.current?.click()} disabled={busy}><Icon name="upload" size="xs" /><span>{t('Choose a CSV file')}</span></button>
            <button type="button" className="button btn-sm" onClick={() => setText(example)}><Icon name="file-text" size="xs" /><span>{t('Start from the example')}</span></button>
            <input ref={file} type="file" accept=".csv,text/csv,text/plain" hidden onChange={e => { const f = e.target.files?.[0]; if (f) void read(f); e.target.value = '' }} />
          </div>
          <Field label={t('Or paste it here')} htmlFor="import-csv">
            <textarea id="import-csv" className="mono-input" rows={8} value={text} spellCheck={false} onChange={e => setText(e.target.value)} />
          </Field>
        </div>
      )}
      {error && <p className="operation-error" role="alert">{error}</p>}
      {rows !== null && (
        <>
          <p className="import-summary" role="status">
            {progress
              ? t('Importing: {done} of {count} machines…', { done: progress.done, count: progress.of })
              : done
                ? t('{added} added, {failed} failed, {problems} left out with problems.', { added: count('added'), failed: count('failed'), problems: count('problem') })
                : t('{ready} ready to import, {problems} with problems, which are left out.', { ready, problems: count('problem') })}
          </p>
          <table className="mini-table import-table">
            <thead><tr><th>{t('Line in the file')}</th><th>{t('Machine')}</th><th>{t('Accounts')}</th><th>{t('Machine groups')}</th><th>{t('State')}</th></tr></thead>
            <tbody>
              {sorted.map(r => (
                <tr key={r.line}>
                  <td className="nowrap">{r.line}</td>
                  <td>
                    <strong>{r.name || '—'}</strong>
                    <div><code className="mono-text">{r.address === 'connector' ? t('Behind NAT') : r.address}</code></div>
                    {r.labels && Object.keys(r.labels).length > 0 && <span className="tag-list">{Object.entries(r.labels).map(([k, v]) => <Tag key={k} name={k} value={v} />)}</span>}
                  </td>
                  <td>{(r.accounts?.length ? r.accounts.map(a => a.name) : ['beacon']).join(', ')}</td>
                  <td>{(r.groups ?? []).map(g => paths.get(g) ?? g).join(', ')}</td>
                  <td>
                    <span className={'pill-status ' + stateTone[r.state]}>{stateText[r.state]}</span>
                    {r.problems?.map(p => <div key={p} className="import-why">{p}</div>)}
                    {r.error && <div className="import-why">{r.error}</div>}
                    {r.state === 'added' && <NextStep row={r} />}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </Drawer>
  )
}

// NextStep says what remains on a machine just imported: its setup to run as root, or its connector.
function NextStep({ row }: { row: ImportRow }) {
  const { t } = useI18n()
  if (row.connector) return <div className="import-why">{t('Behind NAT: set its connector key and run its setup, from the machine\'s page.')}</div>
  if (!row.setup) return null
  return (
    <details className="import-next">
      <summary>{t('Next: run the setup on the machine as root')}</summary>
      <pre className="mono-block">{row.setup}</pre>
      <button type="button" className="button btn-sm" onClick={() => void copyText(row.setup ?? '', t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
    </details>
  )
}
