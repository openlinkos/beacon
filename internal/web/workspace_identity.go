package web

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// The access pages, one kind of thing each: people (each with a page of their own, and the invitations
// and reset links not used yet), agents (each with its tokens, OAuth sign-ins and SSH keys), tokens of
// their own (service tokens, and tokens no agent holds; never an agent's, never a probe's, host's or
// heartbeat's reporting token, which belong to the probe location or monitor they report for) and one's
// own account with one's own SSH keys. Values are in people's words, with the codes beside them.

// scopeWords name what each scope that writes, or reads more than the status, lets its holder do, in the
// order scopePurpose lists them.
func (s *Server) scopeWords() []struct{ scope, word string } {
	return []struct{ scope, word string }{
		{"machines:ssh", s.t("SSH")},
		{"alerts:write", s.t("alerts")},
		{"maintenance:write", s.t("maintenance")},
		{"machines:write", s.t("machine management")},
		{"config:write", s.t("configuration")},
		{"accounts:write", s.t("people")},
		{"secrets:use", s.t("credentials")},
		{"alerts:report", s.t("run reports")},
		{"alerts:send", s.t("sending alerts")},
		{"metrics:read", s.t("reading metrics")},
		{"changes:write", s.t("reporting changes")},
		{"probe:write", s.t("probe results")},
		{"host:write", s.t("host metrics")},
		{"heartbeat:write", s.t("heartbeats")},
		{"sessions:read", s.t("session recordings")},
		{"incidents:write", s.t("incident records")},
		{"status:read", s.t("reading status")},
	}
}

// scopeWord names one scope in a few words, or gives the scope back when it has none.
func (s *Server) scopeWord(scope string) string {
	for _, w := range s.scopeWords() {
		if w.scope == scope {
			return w.word
		}
	}
	return scope
}

// mcpCommands are the commands that add Beacon at mcpURL to Claude Code (for every project of the
// person's) and to Codex: the same on the landing page, the MCP page and an agent's page, and in the
// docs. Both sign in through the browser on first use.
func mcpCommands(mcpURL string) (claude, codex string) {
	return "claude mcp add --transport http --scope user beacon " + mcpURL, "codex mcp add beacon --url " + mcpURL
}

func (s *Server) workspaceEnrollNode(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Rotate  bool   `json:"rotate"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	out, err := s.Bridge.EnrollNode(r.Context(), v.actor(), in.Kind, in.Subject, in.Rotate)
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusCreated, map[string]any{
			"name":    out.Token.Name,
			"token":   out.Secret,
			"kind":    in.Kind,
			"subject": in.Subject,
			"expires": s.clock(out.Token.Expires),
		})
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "enroll.exists", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}
