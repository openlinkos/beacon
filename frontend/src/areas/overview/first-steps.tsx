// FirstSteps: what a new install still needs, for whoever sets Beacon up.
import { useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { toast } from '../../ui'

// Setup is GET /api/v1/setup: the steps the reader may take, in their language and in the order they come, and
// whether Beacon is still being set up. An agent reads the same list with get_setup.
type Setup = { steps: { id: string; done: boolean; title: string; how: { page: string } }[]; left: number; new: boolean }

// FirstSteps is a new install's checklist for whoever sets Beacon up (an owner): each step its name, ticked
// from what Beacon holds rather than from clicks, and a link to where it is done. It is gone once every
// step is done or Beacon is in use, and for good once the person hides it (PUT /me/preferences, in every
// browser).
export function FirstSteps() {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write')
  const configures = useCan('config:write')
  const [hidden, setHidden] = useState(!!me.getting_started_hidden)
  const show = admin && configures && me.kind === 'person' && !hidden
  const setup = useResource<Setup>(show ? '/setup' : null).data
  if (!show || !setup?.new || !setup.left) return null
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
          <small className="muted-text">{setup.steps.length - setup.left}/{setup.steps.length}</small>
        </span>
        <button type="button" className="link-button" onClick={() => void hide()}>{t('Hide')}</button>
      </div>
      <ol className="mon-steps">
        {setup.steps.map(s => (
          <li key={s.id} data-done={s.done || undefined}>
            {s.done
              ? <span className="mon-step-done"><Icon name="check-circle" size="sm" /><span className="sr-only">{t('Done')}</span></span>
              : <span className="mon-step-mark" aria-hidden="true" />}
            <Link href={href(s.how.page)}>{s.title}</Link>
          </li>
        ))}
      </ol>
    </section>
  )
}
