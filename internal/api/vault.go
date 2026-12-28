package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The vault's routes (vault.Service): people with their console session, agents with a token or an
// OAuth grant holding secrets:use, which do what their grants on items, collections and their owner's
// personal vault allow; the service checks who may do what, and keeps a person's what is theirs
// (auth.person_required). A Send's access is public.

type vaultHandler func(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service)

type vaultRoute struct {
	pattern string
	h       vaultHandler
}

const vaultPath = "/api/v1/vault"

var vaultRoutes = []vaultRoute{
	{"GET " + vaultPath, vaultStatus},
	{"POST " + vaultPath + "/verify", vaultVerify},
	{"GET " + vaultPath + "/preferences", vaultPreferences},
	{"PATCH " + vaultPath + "/preferences", vaultSetPreferences},
	{"GET " + vaultPath + "/items", vaultListItems},
	{"POST " + vaultPath + "/items", vaultCreateItem},
	{"GET " + vaultPath + "/items/{id}", vaultGetItem},
	{"PATCH " + vaultPath + "/items/{id}", vaultUpdateItem},
	{"DELETE " + vaultPath + "/items/{id}", vaultTrashItem},
	{"POST " + vaultPath + "/items/bulk", vaultBulk},
	{"POST " + vaultPath + "/items/{id}/restore", vaultRestoreItem},
	{"POST " + vaultPath + "/items/{id}/purge", vaultPurgeItem},
	{"POST " + vaultPath + "/items/{id}/clone", vaultCloneItem},
	{"PUT " + vaultPath + "/items/{id}/password", vaultSetPassword},
	{"POST " + vaultPath + "/items/{id}/password/compare", vaultComparePassword},
	{"POST " + vaultPath + "/logins", vaultSaveLogin},
	{"PUT " + vaultPath + "/items/{id}/totp", vaultSetTOTP},
	{"POST " + vaultPath + "/passkeys", vaultCreatePasskey},
	{"POST " + vaultPath + "/items/{id}/passkeys/{credential}/sign", vaultSignPasskey},
	{"DELETE " + vaultPath + "/items/{id}/passkeys/{credential}", vaultDeletePasskey},
	{"POST " + vaultPath + "/items/{id}/reveal", vaultRevealItem},
	{"POST " + vaultPath + "/items/{id}/totp", vaultItemTOTP},
	{"GET " + vaultPath + "/items/{id}/history", vaultItemHistory},
	{"POST " + vaultPath + "/items/{id}/use", vaultUseItem},
	{"POST " + vaultPath + "/items/{id}/use/resume", vaultResumeUse},
	{"POST " + vaultPath + "/items/{id}/lend", vaultLendItem},
	{"GET " + vaultPath + "/items/{id}/attachments", vaultAttachments},
	{"POST " + vaultPath + "/items/{id}/attachments", vaultUploadAttachment},
	{"POST " + vaultPath + "/items/{id}/attachments/{attachment}/download", vaultDownloadAttachment},
	{"DELETE " + vaultPath + "/items/{id}/attachments/{attachment}", vaultDeleteAttachment},
	{"GET " + vaultPath + "/emergency-access", vaultEmergencyList},
	{"POST " + vaultPath + "/emergency-access", vaultEmergencyInvite},
	{"PATCH " + vaultPath + "/emergency-access/{id}", vaultEmergencyUpdate},
	{"DELETE " + vaultPath + "/emergency-access/{id}", vaultEmergencyRemove},
	{"POST " + vaultPath + "/emergency-access/{id}/accept", vaultEmergencyAccept},
	{"POST " + vaultPath + "/emergency-access/{id}/request", vaultEmergencyRequest},
	{"POST " + vaultPath + "/emergency-access/{id}/approve", vaultEmergencyApprove},
	{"POST " + vaultPath + "/emergency-access/{id}/reject", vaultEmergencyReject},
	{"GET " + vaultPath + "/emergency-access/{id}/items", vaultEmergencyItems},
	{"POST " + vaultPath + "/emergency-access/{id}/takeover", vaultEmergencyTakeover},
	{"GET " + vaultPath + "/folders", vaultFolders},
	{"POST " + vaultPath + "/folders", vaultCreateFolder},
	{"PATCH " + vaultPath + "/folders/{id}", vaultRenameFolder},
	{"DELETE " + vaultPath + "/folders/{id}", vaultDeleteFolder},
	{"GET " + vaultPath + "/collections", vaultCollections},
	{"POST " + vaultPath + "/collections", vaultCreateCollection},
	{"GET " + vaultPath + "/collections/{id}", vaultCollection},
	{"PATCH " + vaultPath + "/collections/{id}", vaultUpdateCollection},
	{"DELETE " + vaultPath + "/collections/{id}", vaultDeleteCollection},
	{"GET " + vaultPath + "/grants", vaultGrants},
	{"POST " + vaultPath + "/grants", vaultCreateGrant},
	{"DELETE " + vaultPath + "/grants/{id}", vaultRevokeGrant},
	{"GET " + vaultPath + "/links", vaultLinks},
	{"POST " + vaultPath + "/links", vaultCreateLink},
	{"DELETE " + vaultPath + "/links/{id}", vaultEndLink},
	{"GET " + vaultPath + "/credentials", vaultCredentials},
	{"POST " + vaultPath + "/generate", vaultGenerate},
	{"GET " + vaultPath + "/sends", vaultSends},
	{"POST " + vaultPath + "/sends", vaultCreateSend},
	{"PATCH " + vaultPath + "/sends/{id}", vaultUpdateSend},
	{"DELETE " + vaultPath + "/sends/{id}", vaultDeleteSend},
	{"PUT " + vaultPath + "/sends/{id}/file", vaultUploadSendFile},
	{"POST " + vaultPath + "/import/preview", vaultImportPreview},
	{"POST " + vaultPath + "/import", vaultImport},
	{"POST " + vaultPath + "/export", vaultExport},
	{"GET " + vaultPath + "/reports", vaultReports},
	{"POST " + vaultPath + "/reports/breaches", vaultBreaches},
}

// vaultPublicRoute and vaultPublicFileRoute are the routes without a credential: a Send's recipient
// opening its link, and downloading a file Send's encrypted file.
const (
	vaultPublicRoute     = "POST " + vaultPath + "/sends/{id}/access"
	vaultPublicFileRoute = "POST " + vaultPath + "/sends/{id}/access/file"
)

func init() {
	Routes = append(Routes, vaultPublicRoute, vaultPublicFileRoute)
	for _, rt := range vaultRoutes {
		Routes = append(Routes, rt.pattern)
	}
}

func (s *Server) registerVault(mux *http.ServeMux) {
	if s.Vault == nil && !s.VaultConfigured {
		return
	}
	for _, rt := range vaultRoutes {
		mux.Handle(rt.pattern, s.withPrincipal("", s.vaultHandle(rt.h)))
	}
	mux.HandleFunc(vaultPublicRoute, s.accessSend)
	mux.HandleFunc(vaultPublicFileRoute, s.downloadSendFile)
}

func (s *Server) vaultHandle(h vaultHandler) func(http.ResponseWriter, *http.Request, store.Principal) {
	return func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		if s.Vault == nil {
			vaultError(w, vault.ErrState)
			return
		}
		run, reason, err := RunOf(r.Header)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		h(w, r.WithContext(vault.WithRun(r.Context(), run, reason)), p, s.Vault)
	}
}

func vaultError(w http.ResponseWriter, err error) {
	status, code, msg := VaultErrorOf(err)
	writeError(w, status, code, msg)
}

// VaultErrorOf is the status, code and message the API, and MCP's vault tools, answer err with: a
// refusal that tells an agent how to get what it asked for (vault.Refusal) in its own words.
func VaultErrorOf(err error) (status int, code, msg string) {
	if errors.Is(err, store.ErrPersonOnly) {
		return http.StatusForbidden, "auth.person_required", store.ErrPersonOnly.Error()
	}
	type answer struct {
		status int
		code   string
	}
	for target, a := range map[error]answer{
		vault.ErrNotFound:          {http.StatusNotFound, "vault.not_found"},
		vault.ErrDenied:            {http.StatusForbidden, "vault.denied"},
		vault.ErrUseOnly:           {http.StatusForbidden, "vault.use_only"},
		vault.ErrDirectoryOff:      {http.StatusForbidden, "vault.directory_off"},
		vault.ErrConflict:          {http.StatusConflict, "vault.conflict"},
		vault.ErrReauth:            {http.StatusForbidden, "vault.reauth_required"},
		vault.ErrPassword:          {http.StatusForbidden, "vault.password_wrong"},
		vault.ErrRateLimited:       {http.StatusTooManyRequests, "vault.rate_limited"},
		vault.ErrNotEmpty:          {http.StatusConflict, "vault.collection_not_empty"},
		vault.ErrLinked:            {http.StatusConflict, "vault.linked"},
		vault.ErrTooManyLinks:      {http.StatusConflict, "vault.too_many_links"},
		vault.ErrPlaceMoved:        {http.StatusConflict, "vault.place_moved"},
		vault.ErrPlaceTaken:        {http.StatusConflict, "vault.place_changed"},
		vault.ErrExposedOff:        {http.StatusConflict, "vault.exposed_check_off"},
		vault.ErrBreachOff:         {http.StatusConflict, "vault.breach_check_off"},
		vault.ErrUpstream:          {http.StatusServiceUnavailable, "vault.upstream"},
		vault.ErrAnchorPending:     {http.StatusServiceUnavailable, "vault.anchor_pending"},
		vault.ErrSendGone:          {http.StatusNotFound, "send.not_found"},
		vault.ErrSendPassword:      {http.StatusUnauthorized, "send.password_required"},
		vault.ErrSendWrongPassword: {http.StatusForbidden, "send.password_wrong"},
		vault.ErrSendTooLarge:      {http.StatusRequestEntityTooLarge, "send.file_too_large"},
		vault.ErrTooLarge:          {http.StatusRequestEntityTooLarge, "vault.attachment_too_large"},
		vault.ErrStorageFull:       {http.StatusRequestEntityTooLarge, "vault.storage_full"},
		vault.ErrEmergency:         {http.StatusConflict, "vault.emergency_state"},
		vault.ErrPasskeyExists:     {http.StatusConflict, "vault.passkey_exists"},
		vault.ErrReflected:         {http.StatusConflict, "secret.reflected"},
		vault.ErrTooShort:          {http.StatusConflict, "secret.too_short"},
		vault.ErrTooWeak:           {http.StatusConflict, "secret.too_weak"},
	} {
		if errors.Is(err, target) {
			if r, ok := errors.AsType[vault.Refusal](err); ok {
				return a.status, a.code, r.Text
			}
			return a.status, a.code, target.Error()
		}
	}
	if errors.Is(err, vault.ErrForwarder) { // says what the service said, never the token
		return http.StatusBadGateway, "vault.forwarder", err.Error()
	}
	if errors.Is(err, vault.ErrInput) {
		return http.StatusBadRequest, "bad_input", err.Error()
	}
	return http.StatusServiceUnavailable, "vault.unavailable", vault.ErrState.Error()
}

func vaultAnswer(w http.ResponseWriter, code int, v any, err error) {
	if err != nil {
		vaultError(w, err)
		return
	}
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, code, v)
}

// readBig is readJSON for the vault's larger bodies (an import file).
func readBig(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_input", "send JSON (Content-Type: application/json)")
		return false
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "the body is not valid JSON for this request: "+err.Error())
		return false
	}
	return true
}

// readOptional reads a body that may be empty.
func readOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.ContentLength == 0 {
		return true
	}
	return readJSON(w, r, v)
}

func vaultStatus(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	until := v.VerifiedUntil(p)
	file, room := v.AttachmentLimits()
	out := map[string]any{
		"attachment_max_bytes":       file,
		"attachment_vault_max_bytes": room,
		"send_file_max_bytes":        v.SendFileMax(),
		"available":                  true,
		"recent_window_seconds":      int(vault.RecentWindow / time.Second),
		"exposed_check":              v.ExposedCheckOn(),
		"breach_check":               v.BreachCheckOn(),
		"manages":                    v.Manages(p),
		"import_formats":             vault.ImportFormats,
		"types":                      vault.Types,
		"permissions":                vault.Permissions,
	}
	if !until.IsZero() {
		out["verified_until"] = until
	}
	writeJSON(w, http.StatusOK, out)
}

// vaultPreferences answers the person's own vault preferences: the domain rules and the forwarding services.
func vaultPreferences(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	out, err := v.Preferences(p)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultSetPreferences(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.PreferencesInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.SetPreferences(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultVerify(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	until, err := v.Verify(p, in.Password)
	vaultAnswer(w, http.StatusOK, map[string]any{"verified_until": until}, err)
}

func vaultListItems(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	q := r.URL.Query()
	f := vault.Filter{Type: q.Get("type"), Folder: q.Get("folder"), Collection: q.Get("collection"), Nested: q.Get("nested") == "true", Search: q.Get("search"),
		Favourite: q.Get("favourite") == "true", Archived: q.Get("archived") == "true", Trash: q.Get("trash") == "true", URI: q.Get("uri"), RPID: q.Get("rp_id")}
	items, err := v.List(p, f)
	out := map[string]any{"items": items}
	if err == nil && q.Get("directory") == "true" {
		out["may_ask_for"], err = v.Directory(p, f)
	}
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultCreateItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.ItemInput
	if !readJSON(w, r, &in) {
		return
	}
	it, err := v.CreateItem(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, it, err)
}

func vaultGetItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	it, err := v.Get(p, r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultUpdateItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.ItemInput
	if !readJSON(w, r, &in) {
		return
	}
	it, err := v.UpdateItem(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultTrashItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	it, err := v.Trash(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultRestoreItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	it, err := v.Restore(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultPurgeItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.Purge(r.Context(), p, viaOf(r), r.PathValue("id")))
}

// vaultBulk does one action on several items, each checked and recorded as the action on it alone; an
// item left as it was says why, with the code the action on it alone would have answered.
func vaultBulk(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.BulkInput
	if !readJSON(w, r, &in) {
		return
	}
	results, err := v.Bulk(r.Context(), p, viaOf(r), in)
	if err != nil {
		vaultError(w, err)
		return
	}
	type outcome struct {
		ID    string      `json:"id"`
		Item  *vault.Item `json:"item,omitempty"`
		Code  string      `json:"code,omitempty"`
		Error string      `json:"error,omitempty"`
	}
	out := make([]outcome, 0, len(results))
	failed := 0
	for _, res := range results {
		o := outcome{ID: res.ID, Item: res.Item}
		if res.Err != nil {
			_, o.Code, o.Error = VaultErrorOf(res.Err)
			failed++
		}
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out, "done": len(out) - failed, "failed": failed})
}

func vaultCloneItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.CloneInput
	if !readOptional(w, r, &in) {
		return
	}
	it, err := v.Clone(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusCreated, it, err)
}

// vaultSaveLogin saves a login from a sign-in form into the person's own vault: what a browser
// extension offers after a form is submitted.
func vaultSaveLogin(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.LoginInput
	if !readJSON(w, r, &in) {
		return
	}
	it, err := v.SaveLogin(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, it, err)
}

type passwordBody struct {
	Password string `json:"password"`
}

// vaultSetPassword changes a login's password, the old one to its history.
func vaultSetPassword(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		passwordBody
		Revision int64 `json:"revision"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	it, err := v.SetPassword(r.Context(), p, viaOf(r), r.PathValue("id"), in.Password, in.Revision)
	vaultAnswer(w, http.StatusOK, it, err)
}

// vaultComparePassword says whether a password differs from a login's own.
func vaultComparePassword(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in passwordBody
	if !readJSON(w, r, &in) {
		return
	}
	changed, err := v.ComparePassword(p, r.PathValue("id"), in.Password)
	vaultAnswer(w, http.StatusOK, map[string]any{"changed": changed}, err)
}

// vaultSetTOTP keeps a TOTP secret in a login: what a browser extension offers after it reads one from a
// QR code on the page.
func vaultSetTOTP(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		TOTP     string `json:"totp"`
		Revision int64  `json:"revision"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	it, err := v.SetTOTP(r.Context(), p, viaOf(r), r.PathValue("id"), in.TOTP, in.Revision)
	vaultAnswer(w, http.StatusOK, it, err)
}

// vaultCreatePasskey makes a passkey for a site's navigator.credentials.create(), in a login of the
// person's or a new one: what a browser extension asks when the person saves a passkey to Beacon.
func vaultCreatePasskey(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.PasskeyInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.CreatePasskey(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, out, err)
}

// vaultSignPasskey signs a site's navigator.credentials.get() with a login's passkey.
func vaultSignPasskey(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.PasskeySignInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.SignPasskey(r.Context(), p, viaOf(r), r.PathValue("id"), r.PathValue("credential"), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

// vaultDeletePasskey removes a passkey from a login, with its private key.
func vaultDeletePasskey(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	it, err := v.DeletePasskey(r.Context(), p, viaOf(r), r.PathValue("id"), r.PathValue("credential"))
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultRevealItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.RevealInput
	if !readOptional(w, r, &in) {
		return
	}
	it, err := v.Reveal(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultItemTOTP(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		Password string `json:"password,omitempty"`
	}
	if !readOptional(w, r, &in) {
		return
	}
	code, err := v.ItemTOTP(r.Context(), p, viaOf(r), r.PathValue("id"), in.Password)
	vaultAnswer(w, http.StatusOK, code, err)
}

func vaultItemHistory(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	hist, err := v.History(p, r.PathValue("id"), limit)
	vaultAnswer(w, http.StatusOK, map[string]any{"activity": hist}, err)
}

func vaultUseItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.UseInput
	if !readOptional(w, r, &in) {
		return
	}
	res, err := v.Use(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, res, err)
}

// vaultLendItem gives fields of an item to a program on the caller's own computer: beacon vault run is its client.
func vaultLendItem(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.ProgramInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.LendProgram(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultResumeUse(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	it, err := v.ResumeUse(r.Context(), p, viaOf(r), r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, it, err)
}

func vaultFolders(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	fs, err := v.Folders(p)
	vaultAnswer(w, http.StatusOK, map[string]any{"folders": fs}, err)
}

type folderBody struct {
	Name string `json:"name"`
}

func vaultCreateFolder(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in folderBody
	if !readJSON(w, r, &in) {
		return
	}
	f, err := v.CreateFolder(r.Context(), p, viaOf(r), in.Name)
	vaultAnswer(w, http.StatusCreated, f, err)
}

func vaultRenameFolder(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in folderBody
	if !readJSON(w, r, &in) {
		return
	}
	f, err := v.RenameFolder(r.Context(), p, viaOf(r), r.PathValue("id"), in.Name)
	vaultAnswer(w, http.StatusOK, f, err)
}

func vaultDeleteFolder(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.DeleteFolder(r.Context(), p, viaOf(r), r.PathValue("id")))
}

func vaultCollections(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	cs, err := v.Collections(p)
	vaultAnswer(w, http.StatusOK, map[string]any{"collections": cs}, err)
}

func vaultCreateCollection(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.CollectionInput
	if !readJSON(w, r, &in) {
		return
	}
	c, err := v.CreateCollection(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, c, err)
}

func vaultCollection(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	c, err := v.Collection(p, r.PathValue("id"))
	vaultAnswer(w, http.StatusOK, c, err)
}

func vaultUpdateCollection(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.CollectionInput
	if !readJSON(w, r, &in) {
		return
	}
	c, err := v.UpdateCollection(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, c, err)
}

func vaultDeleteCollection(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.DeleteCollection(r.Context(), p, viaOf(r), r.PathValue("id")))
}

func vaultGrants(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	q := r.URL.Query()
	gs, err := v.Grants(p, vault.GrantFilter{Item: q.Get("item"), Collection: q.Get("collection"), Agent: q.Get("agent"), Personal: q.Get("personal") == "true"})
	vaultAnswer(w, http.StatusOK, map[string]any{"grants": gs}, err)
}

func vaultCreateGrant(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.GrantInput
	if !readJSON(w, r, &in) {
		return
	}
	g, err := v.CreateGrant(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, g, err)
}

func vaultRevokeGrant(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.RevokeGrant(r.Context(), p, viaOf(r), r.PathValue("id")))
}

// vaultGenerate makes a password, a passphrase or a username; a forwarded email alias comes from the
// person's forwarding service, asked with the token in their vault preferences.
func vaultGenerate(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.GeneratorInput
	if !readOptional(w, r, &in) {
		return
	}
	g, err := v.GenerateFor(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusOK, g, err)
}

func vaultSends(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	ss, err := v.Sends(p)
	vaultAnswer(w, http.StatusOK, map[string]any{"sends": ss}, err)
}

func vaultCreateSend(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	// A file Send's body holds its name and size, encrypted; the file itself comes with PUT /file.
	var in vault.SendInput
	if !readBig(w, r, &in, 128<<10) {
		return
	}
	snd, err := v.CreateSend(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusCreated, snd, err)
}

func vaultUpdateSend(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.SendInput
	if !readBig(w, r, &in, 128<<10) {
		return
	}
	snd, err := v.UpdateSend(r.Context(), p, viaOf(r), r.PathValue("id"), in)
	vaultAnswer(w, http.StatusOK, snd, err)
}

func vaultDeleteSend(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.DeleteSend(r.Context(), p, viaOf(r), r.PathValue("id")))
}

// vaultUploadSendFile takes the body as a file Send's encrypted file, once; its length must be the
// file_size the Send was made with.
func vaultUploadSendFile(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	if r.ContentLength > v.SendFileMax()+28 {
		vaultError(w, vault.ErrSendTooLarge)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTime))
	snd, err := v.UploadSendFile(r.Context(), p, viaOf(r), r.PathValue("id"), r.ContentLength, r.Body)
	vaultAnswer(w, http.StatusOK, snd, err)
}

// sendClient is the address a Send's recipient comes from, for the limits and the audit log.
func (s *Server) sendClient(r *http.Request) string {
	if s.Auth != nil && s.Auth.IP != nil {
		client, _ := s.Auth.IP.ClientIP(r)
		return client.String()
	}
	return r.RemoteAddr
}

// accessSend answers a Send's recipient, with no credential: the link is the key.
func (s *Server) accessSend(w http.ResponseWriter, r *http.Request) {
	if s.Vault == nil {
		vaultError(w, vault.ErrState)
		return
	}
	var in struct {
		Password string `json:"password,omitempty"`
	}
	if !readOptional(w, r, &in) {
		return
	}
	out, err := s.Vault.AccessSend(r.Context(), r.PathValue("id"), in.Password, s.sendClient(r))
	w.Header().Set("Referrer-Policy", "no-referrer")
	vaultAnswer(w, http.StatusOK, out, err)
}

// downloadSendFile streams a file Send's encrypted file to its recipient, with no credential, once the
// view it counts is recorded; the recipient's browser decrypts it.
func (s *Server) downloadSendFile(w http.ResponseWriter, r *http.Request) {
	if s.Vault == nil {
		vaultError(w, vault.ErrState)
		return
	}
	var in struct {
		Password string `json:"password,omitempty"`
	}
	if !readOptional(w, r, &in) {
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	size, file, err := s.Vault.OpenSendFile(r.Context(), r.PathValue("id"), in.Password, s.sendClient(r))
	if err != nil {
		vaultError(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, file); err != nil {
		// The answer has begun: end the connection short of its length, which the browser notices.
		panic(http.ErrAbortHandler)
	}
}

func vaultImportPreview(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultImportWith(w, r, p, v, true)
}

func vaultImport(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultImportWith(w, r, p, v, false)
}

func vaultImportWith(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service, preview bool) {
	var in vault.ImportInput
	if !readBig(w, r, &in, 3*vault.MaxImport/2) {
		return
	}
	out, err := v.Import(r.Context(), p, viaOf(r), in, preview)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultExport(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.ExportInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.Export(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

func vaultReports(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	q := r.URL.Query()
	in := vault.ReportInput{Exposed: q.Get("exposed") == "true"}
	if d := q.Get("old_days"); d != "" {
		n, err := strconv.Atoi(d)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "old_days is a number of days")
			return
		}
		in.OldDays = n
	}
	out, err := v.Reports(r.Context(), p, viaOf(r), in)
	vaultAnswer(w, http.StatusOK, out, err)
}

// vaultBreaches asks Have I Been Pwned which breaches an account was in (POST, so that the address is in
// no URL or access log).
func vaultBreaches(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in struct {
		Account string `json:"account"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	out, err := v.Breaches(r.Context(), p, viaOf(r), in.Account)
	vaultAnswer(w, http.StatusOK, out, err)
}
