// ExportCSV downloads what a list's filters select as a CSV file: the list's own endpoint with
// format=csv, which answers at most 10,000 rows, newest first, and says in its headers how many it holds
// (X-Export-Rows), how many match (X-Total-Count, where known) and whether the cap cut it
// (X-Export-Truncated). The file gets a byte-order mark, so that a spreadsheet reads its UTF-8 as UTF-8.
import { useState } from 'react'
import { Icon } from '../icons'
import { apiURL, ensureOK, errorText } from '../lib/api'
import { useI18n } from '../lib/i18n'
import { toast } from './Toasts'

type Query = Record<string, string | number | undefined | null>

// saveFile hands blob to the browser as a download named name, or as the server's Content-Disposition
// says when it is given and names a file.
export function saveFile(blob: Blob, name: string, disposition?: string | null) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = /filename="?([^";]+)"?/.exec(disposition ?? '')?.[1] ?? name
  document.body.append(a)
  a.click()
  a.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

export function ExportCSV({ path, query }: { path: string; query: Query }) {
  const { t } = useI18n()
  const [busy, setBusy] = useState(false)
  async function run() {
    setBusy(true)
    try {
      const r = await fetch(apiURL(path, { ...query, format: 'csv' }), { credentials: 'same-origin', headers: { Accept: 'text/csv' } })
      await ensureOK(r)
      const text = await r.text()
      const rows = Number(r.headers.get('X-Export-Rows') ?? 0)
      const total = r.headers.get('X-Total-Count')
      const cut = r.headers.get('X-Export-Truncated') === 'true'
      saveFile(new Blob(['\ufeff', text], { type: 'text/csv;charset=utf-8' }), 'beacon-export.csv', r.headers.get('Content-Disposition'))
      if (cut && total) toast(t('Exported the newest {rows} of {total} rows: an export holds at most 10,000. Narrow the filters to export the rest.', { rows, total }), 'info')
      else if (cut) toast(t('Exported the newest {rows} rows; more match, and an export holds at most 10,000. Narrow the filters to export the rest.', { rows }), 'info')
      else toast(t('Exported {rows} rows.', { rows }))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <button type="button" className="button" onClick={() => void run()} disabled={busy} title={t('The rows the filters select, at most 10,000')}>
      <Icon name="download" size="xs" /><span>{t('Export CSV')}</span>
    </button>
  )
}
