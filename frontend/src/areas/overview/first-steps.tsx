// FirstSteps: what a new install still needs, for whoever sets Beacon up.
import { useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { toast } from '../../ui'

// Setup is GET /api/v1/setup: the steps the reader may take, in their language and in the order they come, those
// given with Beacon from the start among them, and whether Beacon is still being set up. An agent reads the same
// list with get_setup.
type Setup = { steps: { id: string; done: boolean; given?: boolean; title: string; how: { page: string } }[]; left: number; new: boolean }

// FirstSteps is a new install's list for whoever sets Beacon up (an owner), in order: each step its name, ticked
// from what Beacon holds rather than from clicks, and a link that opens the form that does it. The first not yet
// done is a button; what was there from the start is no step. It is gone once every step is done or Beacon is in
// use, and for good once the person hides it (PUT /me/preferences, in every browser).
export function FirstSteps() {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write')
  const configures = useCan('config:write')
  const [hidden, setHidden] = useState(!!me.getting_started_hidden)
  const show = admin && configures && me.kind === 'person' && !hidden
  const setup = useResource<Setup>(show ? '/setup' : null).data
  if (!show || !setup?.new || !setup.left) return null
  const steps = setup.steps.filter(s => !s.given)
  const next = steps.find(s => !s.done)
  async function hide() {
    try {
      await api.put('/me/preferences', { getting_started_hidden: true })
      setHidden(true)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  return (
    <section className="card ov-steps" aria-labelledby="first-steps">
      <div className="mon-card-head">
        <span className="mon-steps-head">
          <h2 className="mon-section-title" id="first-steps">{t('Getting started')}</h2>
          <small className="muted-text">{steps.length - setup.left}/{steps.length}</small>
        </span>
        <button type="button" className="link-button" onClick={() => void hide()}>{t('Hide')}</button>
      </div>
      <ol className="mon-steps">
        {steps.map((s, i) => (
          <li key={s.id} data-done={s.done || undefined} aria-current={s === next ? 'step' : undefined}>
            {s.done
              ? <span className="mon-step-done"><Icon name="check-circle" size="sm" /><span className="sr-only">{t('Done')}</span></span>
              : <span className="mon-step-mark" aria-hidden="true">{i + 1}</span>}
            <Link className={s === next ? 'button btn-sm primary' : undefined} href={href(s.how.page)}>{s.title}</Link>
          </li>
        ))}
      </ol>
    </section>
  )
}
