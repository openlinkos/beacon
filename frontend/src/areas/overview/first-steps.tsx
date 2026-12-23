// FirstSteps: what a new install still needs, for whoever sets Beacon up.
import { useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { toast } from '../../ui'
import { ruleChannelsOf } from '../monitoring/rule-channels'
import type { Section } from '../platform/settings-form'
import { isNew } from './new-install'

// firstSteps are what a new install needs to be of use, in the order they come: a place to check from
// (Beacon's own location counts), something to check, someone to tell, something for the public to see,
// a machine to reach, a secret to keep and an agent to work through it.
const firstSteps = [
  { key: 'location', title: msg('Check from a probe location'), path: '/locations' },
  { key: 'monitor', title: msg('Add a monitor'), path: '/monitors/new' },
  { key: 'channel', title: msg('Add a notification channel'), path: '/notifications' },
  { key: 'status', title: msg('Make a status page'), path: '/status-pages' },
  { key: 'machine', title: msg('Add a machine'), path: '/machines' },
  { key: 'vault', title: msg('Keep a secret in the vault'), path: '/vault' },
  { key: 'agent', title: msg('Connect an agent over MCP'), path: '/mcp' },
] as const

// FirstSteps is a new install's checklist for whoever sets Beacon up (an owner): each step its name, ticked
// from what Beacon holds rather than from clicks, and a link to where it is done. It is gone once every
// step is done or Beacon is in use (new-install.ts), and for good once the person hides it (PUT /me/preferences, in
// every browser).
export function FirstSteps({ monitors, machines }: { monitors: number; machines: number }) {
  const { t } = useI18n()
  const me = useMe()
  const admin = useCan('accounts:write')
  const configures = useCan('config:write')
  const owner = admin && configures && me.kind === 'person'
  const [hidden, setHidden] = useState(!!me.getting_started_hidden)
  const people = useResource<{ users?: { created: string }[] }>(owner && !hidden ? '/users' : null)
  const show = owner && !hidden && !!people.data && isNew(people.data.users ?? [], { monitors, machines })
  const locations = useResource<{ locations?: unknown[] }>(show ? '/config/locations' : null)
  const channels = useResource<{ channels?: unknown[] }>(show ? '/notification-channels' : null)
  const alerting = useResource<Section>(show && me.features.settings ? '/settings/alerting' : null)
  const pages = useResource<{ status_pages?: unknown[] }>(show ? '/config/status_pages' : null)
  const items = useResource<{ items?: unknown[] }>(show && me.features.vault ? '/vault/items' : null)
  const agents = useResource<{ agents?: unknown[] }>(show ? '/agents' : null)
  if (!show || [locations, channels, pages, agents].some(r => !r.data) || (me.features.settings && !alerting.data && !alerting.error) || (me.features.vault && !items.data && !items.error)) return null
  const done: Record<string, boolean> = {
    location: (locations.data?.locations?.length ?? 0) > 0, monitor: monitors > 0, channel: (channels.data?.channels?.length ?? 0) > 0 || (!!alerting.data && ruleChannelsOf(alerting.data, t).length > 0),
    status: (pages.data?.status_pages?.length ?? 0) > 0, machine: machines > 0, vault: (items.data?.items?.length ?? 0) > 0,
    agent: (agents.data?.agents?.length ?? 0) > 0,
  }
  const steps = firstSteps.filter(s => s.key !== 'vault' || me.features.vault)
  const count = steps.filter(s => done[s.key]).length
  if (count === steps.length) return null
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
          <small className="muted-text">{count}/{steps.length}</small>
        </span>
        <button type="button" className="link-button" onClick={() => void hide()}>{t('Hide')}</button>
      </div>
      <ol className="mon-steps">
        {steps.map(s => (
          <li key={s.key} data-done={done[s.key] || undefined}>
            {done[s.key]
              ? <span className="mon-step-done"><Icon name="check-circle" size="sm" /><span className="sr-only">{t('Done')}</span></span>
              : <span className="mon-step-mark" aria-hidden="true" />}
            <Link href={href(s.path)}>{t(s.title)}</Link>
          </li>
        ))}
      </ol>
    </section>
  )
}
