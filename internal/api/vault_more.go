package api

import (
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The vault's attachments and emergency access: people only, with their console session. The vault
// checks who may do what.

// transferTime is how long an attachment's upload or download may take: longer than the server's
// timeouts, which are for ordinary requests.
const transferTime = time.Hour

func vaultAttachments(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	as, err := v.Attachments(p, r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, map[string]any{"attachments": as}, err)
}

// vaultUploadAttachment takes the body as the file, named by ?name=, encrypting it as it arrives; a
// body longer than the limit is refused before it is read when its length is announced.
func vaultUploadAttachment(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	name := r.URL.Query().Get("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "bad_input", "name the file: ?name=")
		return
	}
	if limit, _ := v.AttachmentLimits(); r.ContentLength > limit {
		vaultError(w, vault.ErrTooLarge)
		return
	}
	// A large file takes longer than the server's read timeout, which is for ordinary requests.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTime))
	a, err := v.AddAttachment(r.Context(), p, viaOf(r), r.PathValue("id"), name, r.ContentLength, r.Body)
	vaultAnswer(w, http.StatusCreated, a, err)
}

// vaultDownloadAttachment streams an attachment once its download is recorded; a reprompt item's
// password comes in the JSON body.
func vaultDownloadAttachment(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		Password string `json:"password,omitempty"`
	}
	if !readOptional(w, r, &in) {
		return
	}
	a, file, err := v.OpenAttachment(r.Context(), p, viaOf(r), r.PathValue("id"), r.PathValue("attachment"), in.Password)
	if err != nil {
		vaultError(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(a.Size, 10))
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, file); err != nil {
		// The answer has begun: end the connection short of its length, which the client notices.
		slog.Default().WarnContext(r.Context(), "an attachment's download stopped", "err", err)
		panic(http.ErrAbortHandler)
	}
}

func vaultDeleteAttachment(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.DeleteAttachment(r.Context(), p, viaOf(r), r.PathValue("id"), r.PathValue("attachment")))
}

func vaultEmergencyList(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.EmergencyAccessList(p)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyInvite(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.EmergencyInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.InviteEmergencyContact(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, out, err)
}

func vaultEmergencyUpdate(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.EmergencyInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.UpdateEmergencyContact(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyRemove(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.RemoveEmergencyContact(r.Context(), p, viaOf(r), r.PathValue("id")))
}

func vaultEmergencyAccept(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.AcceptEmergencyInvitation(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyRequest(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.RequestEmergencyAccess(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyApprove(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.ApproveEmergencyAccess(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyReject(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.RejectEmergencyAccess(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultEmergencyItems(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	items, err := v.EmergencyItems(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, map[string]any{"items": items}, err)
}

func vaultEmergencyTakeover(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.TakeoverInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.TakeOver(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, out, err)
}
