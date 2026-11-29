import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import type { Incident as IncidentData, Label } from './api'
import { APIError, incidentAction, mutate } from './api'
import { CopyBlock, Empty, Loading, Modal, PageHeading, Signal, useConfirm } from './components'
import { Icon } from './icons'
import { Link, navigate } from './navigation'
import { useResource } from './resources'

// An alert's page also names its incident record once the incident resolved and was kept.
type ActiveIncident = Exclude<IncidentData, { archived: string }> & { Record?: string }

export function Incident({ path, hash, t, csrf }: { path: string; hash: string; t: Label; csrf: string }) {
  const [revision, setRevision] = useState(0)
  const resource = useResource<IncidentData>(path, revision)
  const data = resource.data
  const [confirm, confirmDialog] = useConfirm(t)

  const [busy, setBusy] = useState(false)
  const [statusMsg, setStatusMsg] = useState('')
  const [isError, setIsError] = useState(false)
  const [noteOpen, setNoteOpen] = useState(false)
  const [silenceOpen, setSilenceOpen] = useState(false)
  const [shareOpen, setShareOpen] = useState(false)
  const [sharedLink, setSharedLink] = useState<{ url: string; expires_at: string } | null>(null)

  useEffect(() => {
    if (data && /^#[a-z\d_-]+$/i.test(hash)) document.getElementById(hash.slice(1))?.scrollIntoView()
  }, [data, hash])

  // An episode that is no longer live is kept in the incident history
  useEffect(() => {
    if (data && 'archived' in data) navigate(data.archived, true)
  }, [data])

  if (resource.error) return <Empty icon="triangle-alert">{t('loadError')}</Empty>
  if (!data) return <Loading t={t} />
  if ('archived' in data) return <Loading t={t} />

  const active: ActiveIncident = data
  const detail = active.Detail
  const l = detail.Labels

  async function apply(action: 'ack' | 'notes' | 'probe-now', text?: string) {
    setBusy(true)
    setStatusMsg('')
    setIsError(false)
    try {
      await incidentAction(active.ID, action, csrf, { episode: active.Episode, ackVersion: active.Actions.AckVersion, text })
      setStatusMsg(t('saved'))
      setRevision(n => n + 1)
      return true
    } catch (err) {
      setIsError(true)
      setStatusMsg(t(err instanceof APIError && err.status === 409 ? 'changed' : 'failed'))
      return false
    } finally {
      setBusy(false)
    }
  }

  async function submitNote(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const text = String(new FormData(e.currentTarget).get('text') || '')
    if (await apply('notes', text)) setNoteOpen(false)
  }

  async function submitSilence(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const fd = new FormData(e.currentTarget)
    setBusy(true)
    setStatusMsg('')
    setIsError(false)
    try {
      await mutate('POST', `/alerts/${encodeURIComponent(active.ID)}/silence`, csrf, {
        episode: active.Episode,
        duration: String(fd.get('duration') || '1h'),
        comment: String(fd.get('comment') || ''),
      })
      setSilenceOpen(false)
      setRevision(n => n + 1)
    } catch (err) {
      setIsError(true)
      setStatusMsg(err instanceof APIError ? err.message : t('failed'))
    } finally {
      setBusy(false)
    }
  }

  function endSilence() {
    const id = active.SilenceID
    if (!id) return
    confirm({
      title: t('endSilenceTitle'),
      consequence: t('endSilenceConfirm'),
      confirmLabel: t('endSilence'),
      run: async () => {
        await mutate('DELETE', `/silences/${encodeURIComponent(id)}`, csrf)
        setRevision(n => n + 1)
      },
    })
  }

  async function createShare() {
    setBusy(true)
    try {
      const res = await mutate<{ url: string; expires_at: string }>('POST', `/alerts/${encodeURIComponent(active.ID)}/share-links`, csrf)
      setSharedLink(res)
    } finally {
      setBusy(false)
    }
  }

  function withdrawShares() {
    setShareOpen(false)
    confirm({
      title: t('withdrawShareLinksTitle'),
      consequence: t('withdrawShareLinksConfirm'),
      confirmLabel: t('withdrawShareLinks'),
      run: async () => {
        await mutate('DELETE', `/alerts/${encodeURIComponent(active.ID)}/share-links`, csrf)
        setSharedLink(null)
        setIsError(false)
        setStatusMsg(t('saved'))
      },
    })
  }

  return (
    <div className="page-stack">
      <PageHeading
        title={active.Title}
        backHref="/workspace/alerts"
        backLabel={t('alerts')}
        actions={
          <>
            {active.Record && (
              <Link className="button" href={active.Record}>
                <Icon name="history" size="xs" />
                <span>{t('viewIncidentRecord')}</span>
              </Link>
            )}
            {active.Actions.CanShare && (
              <button type="button" className="button" onClick={() => setShareOpen(true)}>
                <Icon name="external-link" size="xs" />
                <span>{t('shareLink')}</span>
              </button>
            )}
          </>
        }
      />

      <div className="incident-meta">
        <Signal tone={active.StatusTone} pulse={active.StatusTone === 'danger'}>{active.Status}</Signal>
        <Signal tone={active.SeverityTone}>{active.Severity}</Signal>
        {detail.Services?.map(svc => <code key={svc} className="mono-chip">{svc}</code>)}
      </div>

      <div className="incident-layout">
        <aside className="response" aria-labelledby="response-heading">
          <div className="response-head">
            <h2 id="response-heading">{t('incidentResponse')}</h2>
            <span className="response-when">{active.When}</span>
          </div>
          <p className="ownership">{active.Ownership || active.Status}</p>
          {active.Escalation && <p className="response-escalation">{active.Escalation}</p>}
          {active.Phone && <a className="response-phone" href="#timeline">{active.Phone}</a>}
          {detail.PhoneCancellation && (
            <div className="response-cancel">
              <Signal tone={detail.PhonePending ? 'warning' : ''}>{detail.PhoneCancellation}</Signal>
            </div>
          )}

          <div className="response-buttons">
            {active.Actions.CanAck && (
              <button className="button primary" type="button" disabled={busy} onClick={() => void apply('ack')}>
                <Icon name="check" size="xs" />
                <span>{t(active.Actions.TakeOver ? 'takeOver' : 'ack')}</span>
              </button>
            )}
            {active.Actions.CanProbe && (
              <button className="button" type="button" disabled={busy} onClick={() => void apply('probe-now')}>
                <Icon name="refresh-cw" size="xs" />
                <span>{t('checkNow')}</span>
              </button>
            )}
            {active.Actions.CanNote && (
              <button className="button" type="button" disabled={busy} onClick={() => setNoteOpen(true)}>
                <Icon name="plus" size="xs" />
                <span>{t('addNote')}</span>
              </button>
            )}
            {active.Actions.CanSilence && !active.SilenceID && (
              <button className="button" type="button" disabled={busy} onClick={() => setSilenceOpen(true)}>
                <Icon name="timer" size="xs" />
                <span>{t('silence')}</span>
              </button>
            )}
            {active.SilenceID && active.Actions.CanSilence && (
              <button className="button danger" type="button" disabled={busy} onClick={endSilence}>
                <span>{t('endSilence')}</span>
              </button>
            )}
          </div>

          {statusMsg && (
            <p role={isError ? 'alert' : 'status'} className={isError ? 'operation-error' : 'operation-result'}>
              {statusMsg}
            </p>
          )}

          {active.LatestCheck && (
            <div className="response-section">
              <h3>{t('lastCheckedAt')}</h3>
              <p>{active.LatestCheck.Summary}</p>
            </div>
          )}

          {active.Machines?.Items?.length ? (
            <div className="response-section">
              <h3>{active.Machines.Title}</h3>
              <ul className="machine-chips">
                {active.Machines.Items.map(item => (
                  <li key={item.Href}>
                    <Link href={item.Href}>
                      <Icon name="server" size="xs" />
                      <span>{item.V}</span>
                    </Link>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}

          {(active.Delivery || active.Hook || detail.AgentRun) && (
            <div className="response-section">
              {active.Delivery && <p>{active.Delivery}</p>}
              {active.Hook && <p>{active.Hook}</p>}
              {detail.AgentRun && (
                <a className="agent-run-link" href={'#' + (detail.AgentRun.Anchor || 'timeline')}>
                  <Icon name="bot" size="xs" />
                  <span>{detail.AgentRun.Title}</span>
                  <Signal tone={detail.AgentRun.Tone}>{detail.AgentRun.Status}</Signal>
                </a>
              )}
            </div>
          )}

          {detail.Handover.Preview && (
            <div className="response-section">
              <h3>{l.AcknowledgementNote}</h3>
              <p>{detail.Handover.Full || detail.Handover.Preview}</p>
            </div>
          )}
        </aside>

        <div className="incident-evidence">
          <nav className="section-links" aria-label={t('timeline')}>
            <a href="#timeline">{t('timeline')}</a>
            <a href="#probes">{t('checkResults')}</a>
            <a href="#sessions">{t('sessions')}</a>
            <a href="#notes">{t('notes')}</a>
          </nav>

          {active.Description && <p className="incident-description">{active.Description}</p>}

          <section id="timeline" className="evidence-section">
            <h2>{t('timeline')}</h2>
            {active.Events?.length ? (
              <ol className="timeline">
                {active.Events.map((row, index) => (
                  <li key={`${row.ISO}-${index}`} id={row.Anchor || undefined}>
                    <time dateTime={row.ISO}>{row.At}</time>
                    <div className="timeline-body">
                      <p>{row.Text} {row.Href && <Link href={row.Href}>{row.HrefText}</Link>}</p>
                      {row.Detail && <p className="event-detail">{row.Detail}</p>}
                      {row.Probe && (
                        <div className="probe-inline-list">
                          <strong>{row.Probe.Summary}</strong>
                          {row.Probe.Rows?.map((probe, i) => (
                            <div className="probe-inline-row" key={`${probe.Location}-${i}`}>
                              <strong>{probe.Location}</strong>
                              <Signal tone={probe.Tone}>{probe.State}</Signal>
                              <span>{probe.Reason}</span>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  </li>
                ))}
              </ol>
            ) : <Empty icon="clock">{t('none')}</Empty>}
          </section>

          <section id="probes" className="evidence-section">
            <h2>{t('checkResults')}</h2>
            {active.Probes?.length ? (
              <div className="table-scroll">
                <table className="resource-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('location')}</th>
                      <th scope="col">{t('result')}</th>
                      <th scope="col">{t('target')}</th>
                      <th scope="col">{t('reason')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {active.Probes.map((probe, index) => (
                      <tr key={`${probe.Instance}-${index}`}>
                        <td><strong>{probe.Location}</strong></td>
                        <td data-label={t('result')}><Signal tone={probe.Tone}>{probe.State}</Signal></td>
                        <td data-label={t('target')}><code>{probe.Instance}</code></td>
                        <td data-label={t('reason')}>{probe.Reason || probe.Detail || '—'}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : <Empty icon="globe">{active.ProbesError || t('noCheckResults')}</Empty>}
          </section>

          <section id="sessions" className="evidence-section">
            <h2>{t('sessions')}</h2>
            {active.Sessions?.length ? (
              <ul className="evidence-list">
                {active.Sessions.map(session => (
                  <li key={session.ID} className="evidence-row">
                    <div>
                      <Link href={session.Href}><strong>{session.Agent}</strong> · {session.Machine}</Link>
                      <p>{session.Started} · {session.Kind}</p>
                    </div>
                    <Link className="button btn-sm" href={session.Href}>
                      <Icon name="terminal" size="xs" />
                      <span>{t('replay')}</span>
                    </Link>
                  </li>
                ))}
              </ul>
            ) : <Empty icon="terminal">{t('noIncidentSessions')}</Empty>}
          </section>

          <section id="notes" className="evidence-section">
            <h2>{t('notes')}</h2>
            {active.Notes?.length ? (
              <ul className="evidence-list">
                {active.Notes.map((note, index) => (
                  <li key={`${note.ISO}-${index}`}>
                    <div className="note-head">
                      <strong>{note.By}</strong>
                      <time dateTime={note.ISO}>{note.At}</time>
                    </div>
                    <p>{note.Text}</p>
                  </li>
                ))}
              </ul>
            ) : <Empty icon="scroll-text">{t('noNotesYet')}</Empty>}
          </section>
        </div>
      </div>

      <Modal open={noteOpen} title={t('addNote')} onClose={() => setNoteOpen(false)}>
        <form className="ws-form" onSubmit={submitNote}>
          <label className="field">
            <span>{t('note')}</span>
            <textarea name="text" rows={4} maxLength={2000} required />
          </label>
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setNoteOpen(false)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{t('addNote')}</button>
          </div>
        </form>
      </Modal>

      <Modal open={silenceOpen} title={t('silence')} onClose={() => setSilenceOpen(false)}>
        <form className="ws-form" onSubmit={submitSilence}>
          <label className="field">
            <span>{t('silenceFor')}</span>
            <select name="duration" defaultValue="2h">
              <option value="1h">{t('hour1')}</option>
              <option value="2h">{t('hours2')}</option>
              <option value="4h">{t('hours4')}</option>
              <option value="8h">{t('hours8')}</option>
              <option value="24h">{t('hours24')}</option>
            </select>
          </label>
          <label className="field">
            <span>{t('reason')}</span>
            <input name="comment" maxLength={500} required />
          </label>
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setSilenceOpen(false)}>{t('cancel')}</button>
            <button type="submit" className="button primary" disabled={busy}>{t('silence')}</button>
          </div>
        </form>
      </Modal>

      <Modal open={shareOpen} title={t('shareLink')} onClose={() => setShareOpen(false)}>
        <div className="ws-form">
          {sharedLink && (
            <CopyBlock
              title={t('shareLink')}
              label={sharedLink.expires_at}
              code={sharedLink.url}
              copyLabel={t('copy')}
              copiedLabel={t('copied')}
            />
          )}
          <div className="modal-actions">
            <button type="button" className="button danger" disabled={busy} onClick={withdrawShares}>
              {t('withdrawShareLinks')}
            </button>
            <button type="button" className="button primary" disabled={busy} onClick={() => void createShare()}>
              {t('createShareLink')}
            </button>
          </div>
        </div>
      </Modal>
      {confirmDialog}
    </div>
  )
}
