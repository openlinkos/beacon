package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// ---- Unified SSH Keys Hub

func (s *Server) workspaceSSHKeys(w http.ResponseWriter, _ *http.Request, v *viewer) {
	type keyRow struct {
		Holder      string `json:"holder"`
		Agent       string `json:"agent,omitempty"`
		Owner       string `json:"owner,omitempty"`
		Kind        string `json:"kind"` // personal, agent, token
		Fingerprint string `json:"fingerprint"`
		Comment     string `json:"comment,omitempty"`
		Key         string `json:"key"`
		Added       string `json:"added,omitempty"`
		CanRemove   bool   `json:"canRemove"`
	}
	var personal []keyRow
	if keys, err := s.Bridge.SSHKeys(v.actor(), ""); err == nil {
		kind := "personal"
		if !v.person() {
			kind = "token"
		}
		for _, k := range keys {
			added := ""
			if !k.Added.IsZero() {
				added = s.clock(k.Added)
			}
			personal = append(personal, keyRow{
				Holder:      v.name(),
				Kind:        kind,
				Fingerprint: k.Fingerprint,
				Comment:     k.Comment,
				Key:         k.Key,
				Added:       added,
				CanRemove:   true,
			})
		}
	}
	if personal == nil {
		personal = []keyRow{}
	}

	var agentKeys []keyRow
	var agentChoices []string
	if agents, err := s.Bridge.Agents(v.actor(), ""); err == nil {
		for _, ag := range agents {
			agentChoices = append(agentChoices, ag.Name)
			for _, k := range ag.SSHKeys {
				added := ""
				if !k.Added.IsZero() {
					added = s.clock(k.Added)
				}
				agentKeys = append(agentKeys, keyRow{
					Holder:      ag.Owner + " / " + ag.Name,
					Agent:       ag.Name,
					Owner:       ag.Owner,
					Kind:        "agent",
					Fingerprint: k.Fingerprint,
					Comment:     k.Comment,
					Key:         k.Key,
					Added:       added,
					CanRemove:   true,
				})
			}
		}
	}
	if agentKeys == nil {
		agentKeys = []keyRow{}
	}
	if agentChoices == nil {
		agentChoices = []string{}
	}

	hostKey, hostFP, caKey, caFP, address := "", "", "", "", ""
	if s.Settings != nil {
		sv := s.Settings.View()
		hostKey = sv.SSH.HostPublicKey
		hostFP = sv.SSH.HostFingerprint
		caKey = sv.SSH.CAPublicKey
		caFP = sv.SSH.CAFingerprint
		address = sv.Settings.SSH.PublicAddress
	} else if s.SSH != nil {
		hostKey = s.SSH.HostKey()
		caKey = s.SSH.CAPublicKey()
		address = s.SSH.PublicAddress()
	}

	jumpSnippet := ""
	if v.person() && len(personal) > 0 {
		for _, m := range s.machineList(v) {
			if m.Reachable {
				if cfg := s.Bridge.PersonalSSHConfig(v.actor(), m.Name); cfg != "" {
					jumpSnippet = cfg
					break
				}
			}
		}
	}

	workspaceJSON(w, http.StatusOK, map[string]any{
		"canAddPersonal": s.SSH != nil && v.has("machines:ssh"),
		"personalKeys":   personal,
		"agentKeys":      agentKeys,
		"agentChoices":   agentChoices,
		"sshAddress":     address,
		"hostPublicKey":  hostKey,
		"hostKeyFP":      hostFP,
		"caPublicKey":    caKey,
		"caKeyFP":        caFP,
		"jumpConfig":     jumpSnippet,
		"jumpConfigPath": sshgate.PersonalConfigPath,
	})
}

func (s *Server) workspaceAddSSHKey(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Agent   string `json:"agent"`
		Key     string `json:"key"`
		Comment string `json:"comment"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	if in.Agent == "" && !v.has("machines:ssh") {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "machines:ssh permission required")
		return
	}
	k, err := s.Bridge.AddSSHKey(r.Context(), v.actor(), strings.TrimSpace(in.Agent), in.Key, in.Comment)
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusCreated, k)
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "key.exists", s.t("That SSH key is already registered."))
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceRemoveSSHKey(w http.ResponseWriter, r *http.Request, v *viewer) {
	fp := strings.TrimSpace(r.URL.Query().Get("fingerprint"))
	agent := strings.TrimSpace(r.URL.Query().Get("agent"))
	if fp == "" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "fingerprint is required")
		return
	}
	err := s.Bridge.RemoveSSHKey(r.Context(), v.actor(), agent, fp)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "key.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}
