// Self-healing in words: what a healing rule or a person had done about an alert (the alert's agents in the API, and
// its record's events of the kind job), how it went and why not. A run of a saved job is told by its codes
// (internal/bridge/healing.go), whose sentences for the chat and the shared page are in healing_words.go; a
// callback by whether it was reached and what its agent's run reported.
import { answer } from './callback'
import { say } from './refusals'

type T = (key: string, vars?: Record<string, string | number>) => string

// HealingCall is one call of a rule for an alert, or a saved job run from the alert by hand (hook empty).
export type HealingCall = {
  hook: string // the rule's id
  hook_name?: string // what it was called then, when that is not its id
  kind: 'job' | 'webhook' | 'github'
  event: string
  delivery: string
  status: string // pending, ok, failed, refused; a job's also running, skipped
  error?: string // a callback's: "400 Bad Request: what the receiver said", or "no answer: why", with a reason when it was not made
  at: string
  done?: string
  run?: { status: string; exit_code?: number; at: string; by?: string; via?: string } // what a callback's agent reported
  saved_job?: string
  job_name?: string
  machines?: string[]
  by?: string // whose rights a job ran with
  job?: string // the run in the execution history
  reason?: string
}

// Outcome is what of a call says how it went.
type Outcome = Pick<HealingCall, 'kind' | 'status' | 'reason' | 'error' | 'run'>

type State = { text: string; tone: 'success' | 'danger' | 'warning' | 'info' | 'neutral' }

// jobState says how a run of a saved job for an alert stands.
export function jobState(t: T, status: string): State {
  return ({
    pending: { text: t('Waiting'), tone: 'neutral' }, running: { text: t('Running'), tone: 'info' }, ok: { text: t('Succeeded'), tone: 'success' },
    failed: { text: t('Failed'), tone: 'danger' }, skipped: { text: t('Skipped'), tone: 'warning' }, refused: { text: t('Not run'), tone: 'warning' },
  } as Record<string, State>)[status] ?? { text: status, tone: 'neutral' }
}

// callState says how a call went: a job's run, or a callback's by its agent's report, else by whether it was reached.
export function callState(t: T, c: Outcome): State {
  if (c.kind === 'job') return jobState(t, c.status)
  if (!c.run) {
    if (c.reason) return jobState(t, 'refused') // stopped before it was made
    return ({ pending: { text: t('Waiting'), tone: 'neutral' }, ok: { text: t('Reached'), tone: 'neutral' }, failed: { text: answer(c.error).code ? t('Failed') : t('Not reached'), tone: 'danger' } } as Record<string, State>)[c.status]
      ?? { text: c.status, tone: 'neutral' }
  }
  return ({
    running: { text: t('Running'), tone: 'info' }, succeeded: { text: t('Succeeded'), tone: 'success' }, failed: { text: t('Failed'), tone: 'danger' },
    timed_out: { text: t('Timed out'), tone: 'danger' }, not_started: { text: t('Not started'), tone: 'danger' },
  } as Record<string, State>)[c.run.status] ?? { text: c.run.status, tone: 'neutral' }
}

// jobReason says why a job did not run, or what stopped it: by its code, or as the record has it.
export function jobReason(t: T, reason?: string, text?: string): string {
  return ({
    'alert.no_machine': t('The alert names no machine'), 'alert.external': t('The alert came from outside'), 'machine.not_found': t('The machine is not enrolled'),
    'machine.changed': t('The machine was added again'), 'alert.resolved': t('The alert had resolved'), 'rule.gone': t('The rule is off or gone'),
    'agent.disabled': t('The agent that saved the rule is disabled'), 'rule.saver_ended': t('The agent that saved the rule has ended'),
    'job.interrupted': t('Beacon restarted'), 'job.stopped': t('Stopped'), 'job.running': t('The run before is still going'),
    'job.limit': t('It ran 3 times within an hour'), 'schedule.not_found': t('The job is gone'), 'machine.forbidden': t('The account may not run jobs'),
    'access.denied': t('No access to the machine'), 'ssh.paused': t('Access to machines is paused'), 'ssh.disabled': t('The bastion is off'),
    'machine.unreachable': t('The machine cannot be reached'), 'machine.disconnected': t('The machine cannot be reached'),
  } as Record<string, string>)[reason ?? ''] ?? (text ? say(text) : '')
}

// callReason says why a call failed or did not run: a job's by its code, a callback's by what its program reported,
// else by the answer it got, with what the receiver said.
export function callReason(t: T, c: Outcome): string {
  if (c.kind === 'job' || c.reason) return jobReason(t, c.reason, c.error)
  if (c.run) return c.run.exit_code ? t('Exit {code}', { code: c.run.exit_code }) : ''
  if (!c.error || c.status === 'ok') return ''
  const { code, said } = answer(c.error)
  const what = !code ? t('No answer') : code >= 500 ? t('The receiver failed (HTTP {code})', { code }) : t('The receiver refused it (HTTP {code})', { code })
  return [what, said].filter(Boolean).join(' · ')
}

export type JobEvent = { rule?: string; rule_name?: string; by?: string; target_name?: string; result?: string; machines?: string[]; failure_reason?: string; text?: string }

// jobEventText says a run in an alert's record: who or what ran which job, and how it went.
export function jobEventText(t: T, e: JobEvent): { title: string; detail: string } {
  const job = e.target_name ?? ''
  const rule = e.rule_name || e.rule
  const began = e.result !== 'skipped' && e.result !== 'refused'
  return {
    title: !rule ? t('{person} ran job {job}', { person: e.by ?? '', job }) : began ? t('Healing rule {rule} ran job {job}', { rule, job }) : t('Healing rule {rule} did not run', { rule }),
    detail: [began && e.result ? jobState(t, e.result).text : '', (e.machines ?? []).join(', '), jobReason(t, e.failure_reason, e.text)].filter(Boolean).join(' · '),
  }
}
