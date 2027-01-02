package bridge

import (
	"cmp"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secevents"
)

// The alerts Beacon raises from machines' security events (package secevents), in words. What they say
// beside the machine's name is what the machine reported (a user, an address, a program, a path): cleaned
// and cut there, it is put into Beacon's sentence as it is and never read as anything else. Each says where
// a person takes the exception, in the console's words: the exceptions of the security events' page, or SSH
// access for Beacon's own addresses. The settings' keys are in the reference, and in what the detection
// itself wrote (the alert's description annotation, which agents read).

func init() {
	ownAlerts[secevents.AlertLogin] = ownAlert{
		summaries: []string{"Unexpected login on {machine}"}, service: "{machine}",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			todo := msg("{user} signed in from {source}. If the address is yours, add it to the trusted sources in Security events.")
			switch f.annotations["hint"] {
			case "gateway":
				todo = msg("{user} signed in from {source}. If that is the gateway, add it to the trusted sources in Security events.")
			case "unknown":
				todo = msg("{user} signed in from {source}. If that is Beacon, enter it under Addresses machines see in SSH access.")
			case "failures":
				todo = msg("{user} signed in from {source} after {failures} failed logins from there. Check that it was expected.")
			}
			return say(l, msg("Unexpected login on {machine}"), f.values), say(l, todo, reported(f, "user", "source", "failures"))
		},
	}
	ownAlerts[secevents.AlertBrute] = ownAlert{
		summaries: []string{"Login brute force on {machine}"}, service: "{machine}",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			return say(l, msg("Login brute force on {machine}"), f.values),
				say(l, msg("At least 10 logins from {source} failed within 5 minutes. One that succeeds raises Unexpected login."), reported(f, "source"))
		},
	}
	ownAlerts[secevents.AlertProcess] = ownAlert{
		summaries: []string{"Suspicious process on {machine}"}, service: "{machine}",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			todo := msg("{process} started from a temporary directory as {user}. If expected, ignore the process in Security events.")
			switch f.annotations["why"] {
			case "deleted":
				todo = msg("{process} runs as {user} from a deleted executable. If expected, ignore the process in Security events.")
			case "shell":
				todo = msg("{parent} started the shell {process} as {user}. If expected, ignore the process in Security events.")
			}
			return say(l, msg("Suspicious process on {machine}"), f.values), say(l, todo, reported(f, "process", "user", "parent"))
		},
	}
	ownAlerts[secevents.AlertPort] = ownAlert{
		// the second is what the alert was called before: one that began then keeps its summary
		summaries: []string{"Listening port opened on {machine}", "New listening port on {machine}"}, service: "{machine}",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			return say(l, msg("Listening port opened on {machine}"), f.values),
				say(l, msg("{process} listens on {port}. If expected, allow the port in Security events."), reported(f, "process", "port"))
		},
	}
	ownAlerts[secevents.AlertFile] = ownAlert{
		summaries: []string{"Watched file changed on {machine}"}, service: "{machine}",
		words: func(_ *Bridge, l i18n.Lang, f ownFacts) (string, string) {
			todo := msg("{path} was changed. Check who did it in the command records.")
			switch f.annotations["change"] {
			case "created":
				todo = msg("{path} was created. Check who did it in the command records.")
			case "deleted":
				todo = msg("{path} was deleted. Check who did it in the command records.")
			}
			return say(l, msg("Watched file changed on {machine}"), f.values), say(l, todo, reported(f, "path"))
		},
	}
}

// reported are the values of an alert's words that its annotations have: what the machine reported of the
// latest event, a dash for what it did not say.
func reported(f ownFacts, names ...string) map[string]string {
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[name] = cmp.Or(cleanLine(f.annotations[name]), "-")
	}
	return out
}
