// SSH access: how people and agents reach the machines through Beacon's SSH channel. The page's head says whether it is
// on and has the button that pauses it all, what is open included, for everyone who manages machines; the rest is the
// settings' ssh section, for whoever may read the settings.
import { useState } from 'react'
import { Icon } from '../../icons'
import { api, errorText, refresh, useResource } from '../../lib/api'
import { sameDestination } from '../../lib/destination'
import { useI18n } from '../../lib/i18n'
import { useCan, useMe } from '../../lib/session'
import { PageHeader, toast, useConfirm } from '../../ui'
import { SettingsForm } from '../platform/settings-form'
import type { FieldDef, GroupDef, Section } from '../platform/settings-form'
import { passwordItems, tokenItems } from '../vault/linked-secrets'
import type { SSHState } from './types'

// sshSettings is what reads the settings of SSH access.
export const sshSettings = 'config:write|accounts:write'

export function SSHAccessPage() {
  const { t } = useI18n()
  const settings = useCan(sshSettings)
  const section = useResource<Section>(settings ? '/settings/ssh' : null)
  const s3: [string, string] = ['ssh.recordings', 's3']
  const moved: FieldDef['moved'] = (was, now) => !sameDestination(was('ssh.recordings_s3.endpoint'), now('ssh.recordings_s3.endpoint'))
  const groups: GroupDef[] = [
    {
      title: t('Address'),
      fields: [
        { path: 'ssh.public_address', label: t('Public address'), help: t('host:port, such as ssh.example.com:17002'), kind: 'text' },
        { path: 'ssh.source_addresses', label: t('Addresses machines see'), help: t('One per line, for the machines’ firewalls'), kind: 'list' },
      ],
    },
    {
      title: t('Connectivity check'),
      fields: [
        { path: 'ssh.connectivity_check', label: t('Interval'), help: t('Each check is a sign-in in the machine’s sshd log.'), kind: 'select', options: [['5m', t('Every 5 minutes')], ['15m', t('Every 15 minutes')], ['1h', t('Every hour')], ['off', t('Off')]] },
        { path: 'ssh.connectivity_accounts', label: t('Accounts to check'), kind: 'select', options: [['default', t('Default account')], ['all', t('All accounts')]] },
      ],
    },
    {
      title: t('Recordings'),
      fields: [
        { path: 'ssh.keep', label: t('Keep sessions for'), help: t('At least 1 day.'), kind: 'duration' },
        { path: 'ssh.recordings', label: t('Recordings go to'), kind: 'select', options: [['dir', t('This machine')], ['s3', t('S3-compatible storage')]] },
        { path: 'ssh.recordings_s3.endpoint', label: t('S3 endpoint'), kind: 'text', only: s3 },
        { path: 'ssh.recordings_s3.bucket', label: t('S3 bucket'), kind: 'text', only: s3 },
        { path: 'ssh.recordings_s3.region', label: t('S3 region'), kind: 'text', only: s3 },
        { path: '', label: t('S3 access key ID'), kind: 'secret', secret: 's3_access_key_id', configured: 's3_access_key', only: s3, moved, with: 's3_secret_access_key' },
        { path: '', label: t('S3 secret access key'), kind: 'secret', secret: 's3_secret_access_key', configured: 's3_access_key', only: s3, moved, items: [...passwordItems, ...tokenItems] },
      ],
    },
  ]
  return (
    <div className="page-stack">
      <Heading />
      {settings && <SettingsForm id="ssh" from={section} groups={groups} />}
    </div>
  )
}

// Heading is the page's name with whether access is on, paused or off, and the button that closes what is open on
// every machine and refuses new sessions, until an owner resumes it.
function Heading() {
  const { t, format } = useI18n()
  const me = useMe()
  const may = useCan('machines:write') && me.kind === 'person'
  const administers = useCan('accounts:write') // who resumes it: whoever was stopped does not start again by themselves
  const channel = useResource<SSHState>('/ssh')
  const [confirm, confirmDialog] = useConfirm()
  const [busy, setBusy] = useState(false)
  const paused = channel.data?.paused ?? me.features.ssh_paused
  const told = () => Promise.all([refresh('/me'), refresh('/ssh')]) // the whole console shows it
  function pause() {
    confirm({
      title: t('Pause all SSH access'),
      consequence: t('Every session on machines, clusters and databases closes, and none opens until an owner resumes.'),
      confirmLabel: t('Pause'),
      run: async () => {
        await api.post('/ssh/pause')
        await told()
      },
    })
  }
  async function resume() {
    setBusy(true)
    try {
      await api.post('/ssh/resume')
      await told()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <PageHeader title={t('SSH access')}
        badge={channel.data?.enabled === false ? <span className="pill-status neutral">{t('Off')}</span>
          : paused ? <span className="pill-status danger">{t('Paused')}</span> : <span className="pill-status success">{t('On')}</span>}
        meta={paused && channel.data?.paused_since && [t('Paused since {time}', { time: format.dateTime(channel.data.paused_since) }), !administers && t('An owner resumes it.')].filter(Boolean).join(' · ')}
        actions={may && channel.data?.enabled && (paused
          ? administers && <button type="button" className="button primary" disabled={busy} onClick={() => void resume()}><Icon name="play" size="xs" /><span>{t('Resume SSH access')}</span></button>
          : <button type="button" className="button danger" onClick={pause}><Icon name="pause" size="xs" /><span>{t('Pause all SSH access')}</span></button>)} />
      {confirmDialog}
    </>
  )
}
