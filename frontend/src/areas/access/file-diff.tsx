// What a file written became (GET /file-transfers/{id}/diff), for its transfer's unfolded row.
import { useEffect, useState } from 'react'
import { api, errorText } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { SkeletonRows } from '../../ui'

// FileDiff reads what a file transfer kept of the file it wrote.
export function FileDiff({ seq }: { seq: number }) {
  const { t } = useI18n()
  const [d, setD] = useState<{ diff?: string; note?: string; sha256_before?: string; sha256_after?: string } | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api.get<{ diff?: string; note?: string; sha256_before?: string; sha256_after?: string }>('/file-transfers/' + seq + '/diff')
      .then(setD).catch(err => setError(errorText(err)))
  }, [seq])
  if (error) return <p className="operation-error" role="alert">{error}</p>
  if (!d) return <SkeletonRows rows={2} />
  return (
    <div className="tl-detail">
      {d.note && <p className="muted-text">{d.note}</p>}
      {(d.sha256_before || d.sha256_after) && (
        <p className="muted-text mono-text tl-hashes">
          {t('SHA-256 before')} {d.sha256_before ? d.sha256_before.slice(0, 16) + '…' : '–'} · {t('after')} {d.sha256_after ? d.sha256_after.slice(0, 16) + '…' : '–'}
        </p>
      )}
      {d.diff && (
        <pre className="tl-output tl-diff">
          {d.diff.split('\n').map((line, i) => (
            <span key={i} className={line.startsWith('+') && !line.startsWith('+++') ? 'add' : line.startsWith('-') && !line.startsWith('---') ? 'del' : line.startsWith('@@') ? 'hunk' : ''}>
              {line + '\n'}
            </span>
          ))}
        </pre>
      )}
    </div>
  )
}
