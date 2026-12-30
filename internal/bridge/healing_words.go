package bridge

import (
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What cards, the chat and the shared page of an alert say of a run of a saved job for it.

// RuleCalled is the healing rule of a job's run for people, empty for one by hand.
func (e Event) RuleCalled() string {
	if e.RuleName != "" {
		return e.RuleName
	}
	return e.Rule
}

// JobRunWords say a run in lang: who or what ran which job, and how it went. Rule is the healing rule, none
// for a run by hand, By who did.
func JobRunWords(lang i18n.Lang, rule, by, job, status string, machines []string, reason, text string) (title, detail string) {
	started := status != store.CallSkipped && status != store.CallRefused
	switch {
	case rule == "":
		title = i18n.T(lang, "%s ran job %s", by, job)
	case started:
		title = i18n.T(lang, "Healing rule %s ran job %s", rule, job)
	default:
		title = i18n.T(lang, "Healing rule %s did not run", rule)
	}
	var parts []string
	switch status {
	case "ok":
		parts = append(parts, i18n.T(lang, "Succeeded"))
	case "failed":
		parts = append(parts, i18n.T(lang, "Failed"))
	case "pending":
		parts = append(parts, i18n.T(lang, "Pending"))
	case store.CallRunning:
		parts = append(parts, i18n.T(lang, "Running"))
	}
	if len(machines) > 0 {
		parts = append(parts, strings.Join(machines, ", "))
	}
	if why := runReason(lang, reason, text); why != "" {
		parts = append(parts, why)
	}
	return title, strings.Join(parts, " · ")
}

// onCard reports whether an alert's card shows a call: a run of a saved job, or one that was refused. What became
// of telling an HTTP address or a workflow is in the alert's record, on its page.
func onCard(c store.AgentCall) bool { return c.Kind == store.KindJob || c.Status == store.CallRefused }

// healingLines are a card's lines about the jobs run for its alert, one for each run.
func (b *Bridge) healingLines(g *store.Group) []string {
	var out []string
	for _, c := range g.Agents {
		if onCard(c) {
			title, detail := JobRunWords(b.rt().Lang, c.Called(), b.d.Store.Called(c.By), c.JobName, c.Status, c.Machines, c.Reason, cleanLine(c.Error))
			out = append(out, b.t("**Self-healing**: %s", mdEscape(title+" · "+detail)))
		}
	}
	return out
}

// runReason says why a run did not start or ended badly: by its code, or as the record has it.
func runReason(lang i18n.Lang, reason, text string) string {
	switch reason {
	case reasonNoMachine:
		return i18n.T(lang, "The alert names no machine")
	case reasonExternal:
		return i18n.T(lang, "The alert came from outside")
	case reasonNoEnrolled:
		return i18n.T(lang, "The machine is not enrolled")
	case reasonRegistered:
		return i18n.T(lang, "The machine was added again")
	case reasonResolved:
		return i18n.T(lang, "The alert had resolved")
	case reasonRuleGone:
		return i18n.T(lang, "The rule is off or gone")
	case reasonInterrupted:
		return i18n.T(lang, "Beacon restarted")
	case reasonStopped:
		return i18n.T(lang, "Stopped")
	case reasonDisabled:
		return i18n.T(lang, "The agent that saved the rule is disabled")
	case reasonSaverEnded:
		return i18n.T(lang, "The agent that saved the rule has ended")
	case "job.running":
		return i18n.T(lang, "The run before is still going")
	case "job.limit":
		return i18n.T(lang, "It ran 3 times within an hour")
	case "schedule.not_found":
		return i18n.T(lang, "The job is gone")
	case "machine.forbidden":
		return i18n.T(lang, "The account may not run jobs")
	case "access.denied":
		return i18n.T(lang, "No access to the machine")
	case codePaused:
		return i18n.T(lang, "Access to machines is paused")
	case codeDisabled:
		return i18n.T(lang, "The bastion is off")
	case "machine.unreachable", "machine.disconnected":
		return i18n.T(lang, "The machine cannot be reached")
	}
	return text
}
