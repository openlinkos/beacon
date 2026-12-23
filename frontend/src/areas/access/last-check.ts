// The last check of a cluster or of a database's login. The API keeps none with the object, but each check made
// is in the audit log with what it found, and is read from there by whoever may read the log.
import { useMemo } from 'react'
import { useResource } from '../../lib/api'
import { useCan } from '../../lib/session'
import type { KubeRequest } from './types'

export type AuditEntry = { seq: number; time: string; actor: string; via: string; action: string; target?: string; detail?: string; kube?: KubeRequest }
export type LastCheck = { status: string; at: string; version?: string; problem?: string }

const read = (action: string) => ({ query: { action, limit: 500 }, interval: 60_000 })

// useClusterChecks are the clusters' last checks by name: ready, refused (the credential) or unreachable.
export function useClusterChecks() {
  const log = useResource<{ entries: AuditEntry[] }>(useCan('status:read') ? '/audit' : null, read('cluster_check'))
  const last = useMemo(() => {
    const out = new Map<string, LastCheck>()
    for (const e of log.data?.entries ?? []) {
      const name = e.target?.replace(/^cluster:/, '') ?? ''
      const found = /^reachable (true|false), authenticated (true|false)(?:, ([^:]+))?(?:: ([^]*))?$/.exec(e.detail ?? '')
      if (!found || out.has(name)) continue // the newest comes first
      out.set(name, { status: found[2] === 'true' ? 'ready' : found[1] === 'true' ? 'refused' : 'unreachable', at: e.time, version: found[3], problem: found[4] })
    }
    return out
  }, [log.data])
  return { last, reload: log.reload }
}

// useLoginChecks are the last checks of the databases' logins, by DATABASE/ACCOUNT, with the API's own status.
export function useLoginChecks() {
  const log = useResource<{ entries: AuditEntry[] }>(useCan('status:read') ? '/audit' : null, read('database_check'))
  const last = useMemo(() => {
    const out = new Map<string, LastCheck>()
    for (const e of log.data?.entries ?? []) {
      const found = /^\S+ account (.+): (\w+)$/.exec(e.detail ?? '')
      const key = (e.target?.replace(/^database:/, '') ?? '') + '/' + (found?.[1] ?? '')
      if (found && found[2] !== 'started' && !out.has(key)) out.set(key, { status: found[2], at: e.time })
    }
    return out
  }, [log.data])
  return { last, reload: log.reload }
}
