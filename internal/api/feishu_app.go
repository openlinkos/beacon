package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The Feishu app, created by scanning: Feishu's one-click app creation (feishu.Registrar), which this server asks for
// and waits on, so that the dialog may be closed and an agent may hand its person the link.
//
//	POST   /settings/alerting/feishu-app        asks Feishu for a page, whose address it answers
//	GET    /settings/alerting/feishu-app        how far it is: waiting, connected, denied, expired or failed
//	DELETE /settings/alerting/feishu-app        ends it
//	POST   /settings/alerting/feishu-app/check  what the app in force still needs
//
// Whoever confirms on the page becomes a recipient, so all but the last are for who may choose the recipients
// (config.ErrRecipients), and whether they still may is asked again before anything is saved. The app's secret goes
// from Feishu's answer into the settings' sealed secrets, by the same way as one typed in, and nowhere else. One is
// open at a time, in memory alone: a restart ends it, and an app confirmed afterwards is connected by hand.

const feishuAppPath = "/api/v1/settings/alerting/feishu-app"

func init() {
	Routes = append(Routes, "POST "+feishuAppPath, "GET "+feishuAppPath, "DELETE "+feishuAppPath, "POST "+feishuAppPath+"/check")
}

func (s *Server) registerFeishuApp(mux *http.ServeMux) {
	mux.Handle("POST "+feishuAppPath, s.withPrincipal("accounts:write", s.startFeishuApp))
	mux.Handle("GET "+feishuAppPath, s.withPrincipal("accounts:write", s.getFeishuApp))
	mux.Handle("DELETE "+feishuAppPath, s.withPrincipal("accounts:write", s.stopFeishuApp))
	mux.Handle("POST "+feishuAppPath+"/check", s.withPrincipal("accounts:write", s.checkFeishuApp))
}

// The states of an app being created.
const (
	appNone      = "none"
	appWaiting   = "waiting"
	appConnected = "connected"
	appDenied    = "denied"
	appExpired   = "expired"
	appFailed    = "failed"
)

// maxRecipientName bounds a recipient's name, in characters.
const maxRecipientName = 100

// FeishuAppView is the app being created as p reads it. The link is only for who started it and their agents: whoever
// opens it and confirms becomes a recipient under the name it was started with.
type FeishuAppView struct {
	State     string    `json:"state"`
	URL       string    `json:"url,omitempty"`    // where the person confirms, in a browser or as a QR code
	Expires   time.Time `json:"expires,omitzero"` // while it waits
	StartedBy string    `json:"started_by,omitempty"`
	Recipient string    `json:"recipient,omitempty"`
	AppID     string    `json:"app_id,omitempty"`
	Error     string    `json:"error,omitempty"` // why it failed
	Checking  bool      `json:"checking,omitempty"`
	Steps     []AppStep `json:"steps,omitempty"`

	LastAnswer   string    `json:"last_answer,omitempty"` // Feishu's, while it waits: feishu.AnswerPending and the others
	LastAnswerAt time.Time `json:"last_answer_at,omitzero"`
}

// AppStep is one thing the app needs, in the order a person does them.
type AppStep struct {
	ID    string `json:"id"`
	State string `json:"state"` // done, todo, unknown or optional
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`  // the page of the app on the open platform where it is done
	Page  string `json:"page,omitempty"` // or of the console, under /workspace
	Error string `json:"error,omitempty"`
}

// feishuFlow holds the one there is.
type feishuFlow struct {
	mu  sync.Mutex
	now *feishuConnect
}

type feishuConnect struct {
	state     string
	url       string
	expires   time.Time
	who       bridge.Actor
	user      string // whose link it is
	domain    string
	recipient string
	replace   bool
	stop      context.CancelFunc
	answer    string // Feishu's last while it waits, in one word
	answered  time.Time
	saving    bool // the person confirmed, and the app goes into the settings: too late to end it

	appID    string
	at       string   // the app's edition, once it is known
	stale    []string // recipients with an open ID of the app before
	err      string
	checking bool
	check    *channels.AppCheck
}

func (c *feishuConnect) open() bool { return c != nil && (c.state == appWaiting || c.checking) }

// mayConnectFeishu reports whether p may connect an app, whose first act is to make someone a recipient; it answers a
// refusal, by the rule of the settings themselves.
func (s *Server) mayConnectFeishu(w http.ResponseWriter, p store.Principal) bool {
	if !mayChange(w, p, true) {
		return false
	}
	if !p.Administers() {
		writeError(w, http.StatusForbidden, "auth.scope", config.ErrRecipients.Error())
		return false
	}
	if s.Settings == nil || s.Channels == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return false
	}
	return true
}

func (s *Server) registrar() *feishu.Registrar {
	if s.Feishu != nil {
		return s.Feishu
	}
	return &feishu.Registrar{}
}

func (s *Server) startFeishuApp(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !s.mayConnectFeishu(w, p) {
		return
	}
	var in struct {
		Domain    string `json:"domain"`
		Recipient string `json:"recipient"`
		Replace   bool   `json:"replace"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	cfg, _ := s.Settings.Current()
	c := &feishuConnect{state: appWaiting, who: who, user: p.User, replace: in.Replace,
		domain: cmp.Or(in.Domain, cfg.Feishu.Domain, "feishu"), recipient: strings.TrimSpace(in.Recipient)}
	if c.recipient == "" {
		a, _ := s.Auth.Store.Account(p.User)
		c.recipient = cmp.Or(strings.TrimSpace(a.DisplayName), p.User)
	}
	switch {
	case c.domain != "feishu" && c.domain != "lark":
		writeError(w, http.StatusBadRequest, "bad_input", "domain is one of feishu, lark")
		return
	case utf8.RuneCountInString(c.recipient) > maxRecipientName || strings.ContainsFunc(c.recipient, func(r rune) bool { return r < ' ' }):
		writeError(w, http.StatusBadRequest, "bad_input", fmt.Sprintf("recipient is a name of at most %d characters, in one line", maxRecipientName))
		return
	case cfg.Secrets.FeishuAppID != "" && !in.Replace:
		writeError(w, http.StatusConflict, "feishu_app.exists", appExists)
		return
	case store.Rehearsing(r.Context()):
		writeJSON(w, http.StatusOK, FeishuAppView{State: appNone})
		return
	}

	s.feishuApp.mu.Lock()
	if now := s.feishuApp.now; now.open() {
		same := now.url != "" && now.state == appWaiting && now.user == c.user && now.domain == c.domain && now.recipient == c.recipient && now.replace == c.replace
		view, busy := s.appView(p, now), appBusy(now)
		s.feishuApp.mu.Unlock()
		if same {
			writeJSON(w, http.StatusOK, view)
			return
		}
		writeError(w, http.StatusConflict, "feishu_app.open", busy)
		return
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
	c.stop = stop
	s.feishuApp.now = c
	s.feishuApp.mu.Unlock()

	drop := func() {
		stop()
		s.feishuApp.mu.Lock()
		defer s.feishuApp.mu.Unlock()
		if s.feishuApp.now == c {
			s.feishuApp.now = nil
		}
	}
	reg, err := s.registrar().Begin(r.Context(), c.domain, "Beacon", i18n.T(p.Lang, "Alert cards with buttons"))
	if err != nil {
		drop()
		s.Log.Warn("Feishu gave no page to create the app on", "err", err)
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
		return
	}
	if err := s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason,
		Action: "feishu_app_start", Target: c.domain, Detail: "recipient " + c.recipient}); err != nil {
		drop()
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", "it could not be put on the audit log, so nothing was started")
		return
	}
	s.feishuApp.mu.Lock()
	c.url, c.expires = reg.URL, s.Auth.now().Add(reg.Open)
	ended := s.feishuApp.now != c // meanwhile, by someone else
	view := s.appView(p, c)
	s.feishuApp.mu.Unlock()
	if ended {
		stop()
		view = FeishuAppView{State: appNone}
	} else {
		go s.awaitFeishuApp(ctx, c, reg)
	}
	writeJSON(w, http.StatusCreated, view)
}

const appExists = "a Feishu app is connected already; send replace: true to connect another in its place: the cards of the app before stay in the chats as they are, their buttons no longer work, and each recipient needs an open ID in the new app"

func appBusy(c *feishuConnect) string {
	if c.state != appWaiting {
		return "a Feishu app of " + c.who.Name + "'s is being connected; try again in a minute"
	}
	text := c.who.Name + " is creating a Feishu app already"
	if !c.expires.IsZero() {
		text += ", until " + c.expires.UTC().Format("15:04") + " UTC at the latest"
	}
	return text + "; DELETE ends it"
}

// awaitFeishuApp waits for the person, saves the app they created and checks it.
func (s *Server) awaitFeishuApp(ctx context.Context, c *feishuConnect, reg *feishu.Registration) {
	defer c.stop()
	reg.Answered = func(answer string) { s.feishuAnswered(c, answer) }
	waiting, done := context.WithTimeout(ctx, reg.Open)
	app, err := s.registrar().Wait(waiting, reg)
	done()
	if errors.Is(err, context.Canceled) { // ended by DELETE
		return
	}
	s.feishuApp.mu.Lock()
	ended := s.feishuApp.now != c // as Feishu answered: whoever ended it was told that nothing is connected
	c.saving = !ended && err == nil
	c.answer, c.answered = "", time.Time{} // it waits for Feishu no more
	s.feishuApp.mu.Unlock()
	if ended {
		return
	}
	var cfg *config.Config
	var stale []string
	if err == nil {
		cfg, stale, err = s.saveFeishuApp(ctx, c, app)
	}
	s.feishuApp.mu.Lock()
	c.saving, c.url, c.appID, c.at, c.stale = false, "", app.ID, app.Domain, stale
	switch {
	case err == nil:
		c.state, c.checking = appConnected, true
	case errors.Is(err, feishu.ErrDenied):
		c.state = appDenied
	case errors.Is(err, feishu.ErrExpired), errors.Is(err, context.DeadlineExceeded):
		c.state = appExpired
	default:
		c.state, c.err = appFailed, err.Error()
	}
	s.feishuApp.mu.Unlock()
	if err != nil {
		s.Log.Warn("the Feishu app was not connected", "app", app.ID, "err", err)
		return
	}
	s.Log.Info("the Feishu app is connected", "app", app.ID)
	for range 15 { // the long connection takes a moment
		if used, up := s.Bridge.FeishuListening(); !used || up || s.registrar().Rest(ctx, time.Second) != nil {
			break
		}
	}
	check, err := s.Channels.CheckFeishuApp(ctx, channels.Actor{Name: c.who.Name, Via: c.who.Via, Run: c.who.Run, Reason: c.who.Reason}, cfg)
	if err != nil {
		s.Log.Warn("the Feishu app could not be checked", "app", app.ID, "err", err)
	}
	s.feishuApp.mu.Lock()
	c.checking = false
	if err == nil {
		c.check = &check
	}
	s.feishuApp.mu.Unlock()
}

// feishuAnswered keeps what Feishu last answered about c and when, so that one that goes on waiting says why. The log has
// a line whenever the answer is another one, not for each.
func (s *Server) feishuAnswered(c *feishuConnect, answer string) {
	s.feishuApp.mu.Lock()
	another := c.answer != answer
	c.answer, c.answered = answer, s.Auth.now()
	s.feishuApp.mu.Unlock()
	if another {
		s.Log.Info("waiting for the Feishu app to be confirmed", "answer", answer)
	}
}

// saveFeishuApp puts the app into the settings with the rights whoever started it has now: its ID and secret, sealed as
// those typed in, its edition, callbacks over the long connection, and the person who confirmed as a recipient. stale
// are the recipients whose open IDs are of the app before.
func (s *Server) saveFeishuApp(ctx context.Context, c *feishuConnect, app feishu.NewApp) (cfg *config.Config, stale []string, err error) {
	for range 5 { // when someone saves the settings meanwhile
		p, ok := s.Auth.Store.PrincipalWith(c.who.Key, c.who.Cred)
		if !ok || !maySettings(p, true) || !p.Administers() {
			return nil, nil, errors.New("whoever started it may no longer choose the recipients; the app is created in Feishu and not connected")
		}
		view := s.Settings.View()
		had, before := s.Settings.Linked(), s.feishuAppID()
		if before != "" && !c.replace {
			return nil, nil, errors.New("another Feishu app was connected meanwhile; this one is created in Feishu and not connected")
		}
		b, err := json.Marshal(view.Settings)
		if err != nil {
			return nil, nil, err
		}
		var next config.Config
		if err := json.Unmarshal(b, &next); err != nil {
			return nil, nil, err
		}
		next.Feishu.Domain, next.Feishu.Callback = app.Domain, "websocket"
		next.Feishu.OnCall, stale = withRecipient(next.Feishu.OnCall, c.recipient, app.OpenID)
		upd := config.SettingsInput{IfVersion: view.Version, Settings: &next, Secrets: &config.SecretUpdates{FeishuAppID: &app.ID, FeishuAppSecret: &app.Secret},
			Note: fmt.Sprintf("connected the Feishu app %s with %q as a recipient", app.ID, c.recipient)}
		upd.SavedBy(p, store.Cause{Run: c.who.Run, Reason: c.who.Reason})
		cfg, after, err := s.Settings.Update(ctx, c.who.Name, c.who.Via, upd)
		if errors.Is(err, config.ErrSettingsConflict) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("the settings were not saved: %w", err)
		}
		s.unlinks(ctx, p, c.who.Via, config.LinkKind, had, nil)
		s.Bridge.AnnounceSettingsChange(ctx, c.who, after.Version)
		return cfg, stale, nil
	}
	return nil, nil, fmt.Errorf("the settings were not saved: %w", config.ErrSettingsConflict)
}

// withRecipient is people with one of this name who has this open ID: the one there is of that name keeps their other
// chats, or one is added. The open IDs of everyone else are of another app, and theirs are answered as stale.
func withRecipient(people []config.OnCaller, name, openID string) (out []config.OnCaller, stale []string) {
	out = slices.Clone(people)
	at := slices.IndexFunc(out, func(p config.OnCaller) bool { return strings.EqualFold(p.Name, name) })
	if at < 0 {
		at = len(out)
		out = append(out, config.OnCaller{Name: name})
	}
	out[at].OpenID = openID
	for i, p := range out {
		if i != at && p.OpenID != "" {
			stale = append(stale, p.Name)
		}
	}
	return out, stale
}

func (s *Server) feishuAppID() string {
	cfg, _ := s.Settings.Current()
	return cfg.Secrets.FeishuAppID
}

func (s *Server) getFeishuApp(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	if !s.mayConnectFeishu(w, p) {
		return
	}
	s.feishuApp.mu.Lock()
	view := s.appView(p, s.feishuApp.now)
	s.feishuApp.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) stopFeishuApp(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !s.mayConnectFeishu(w, p) {
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	if store.Rehearsing(r.Context()) {
		writeJSON(w, http.StatusOK, FeishuAppView{State: appNone})
		return
	}
	s.feishuApp.mu.Lock()
	c := s.feishuApp.now
	waiting := c != nil && c.state == appWaiting && !c.saving
	if waiting {
		c.stop()
	}
	if !c.open() || waiting { // one that is confirmed stays, while it is saved and checked
		s.feishuApp.now = nil
	}
	view := s.appView(p, s.feishuApp.now)
	s.feishuApp.mu.Unlock()
	if waiting {
		if err := s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason,
			Action: "feishu_app_stop", Target: c.domain, Detail: "started by " + c.who.Name}); err != nil {
			s.Log.Error("the end of a Feishu app's creation is not on the audit log", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, view)
}

// checkFeishuApp checks the app in force, however it was connected, and answers what it still needs. It sends a test
// card, as POST /settings/alerting/test does, for whoever may do that.
func (s *Server) checkFeishuApp(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	if s.Settings == nil || s.Channels == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	cfg, _ := s.Settings.Current()
	switch {
	case cfg.Secrets.FeishuAppID == "":
		writeError(w, http.StatusConflict, "feishu_app.none", "no Feishu app is connected; POST "+feishuAppPath+" creates one")
		return
	case store.Rehearsing(r.Context()):
		writeJSON(w, http.StatusOK, FeishuAppView{State: appConnected})
		return
	}
	check, err := s.Channels.CheckFeishuApp(r.Context(), channels.Actor{Name: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason}, cfg)
	if err != nil {
		s.channelError(w, err)
		return
	}
	view := FeishuAppView{State: appConnected, AppID: cfg.Secrets.FeishuAppID}
	s.feishuApp.mu.Lock()
	var stale []string
	if c := s.feishuApp.now; c != nil && c.state == appConnected && c.appID == view.AppID {
		c.check, view.Recipient, stale = &check, c.recipient, c.stale
	}
	s.feishuApp.mu.Unlock()
	view.Steps = appSteps(p.Lang, cfg, &check, stale)
	writeJSON(w, http.StatusOK, view)
}

// appView is c as p reads it. An app that another has replaced since, or that was taken out, is none. The flow is
// locked.
func (s *Server) appView(p store.Principal, c *feishuConnect) FeishuAppView {
	if c == nil {
		return FeishuAppView{State: appNone}
	}
	cfg, _ := s.Settings.Current()
	if c.state == appConnected && cfg.Secrets.FeishuAppID != c.appID {
		return FeishuAppView{State: appNone}
	}
	out := FeishuAppView{State: c.state, StartedBy: c.who.Name, Recipient: c.recipient, AppID: c.appID, Error: c.err, Checking: c.checking}
	if c.state == appWaiting {
		out.Expires, out.LastAnswer, out.LastAnswerAt = c.expires, c.answer, c.answered
		if p.User == c.user {
			out.URL = c.url
		}
	}
	switch {
	case c.state == appConnected && !c.checking:
		out.Steps = appSteps(p.Lang, cfg, c.check, c.stale)
	case c.state == appFailed && c.appID != "": // created all the same: its person goes on by hand
		out.Steps = []AppStep{{ID: "credentials", State: "todo", Title: i18n.T(p.Lang, "Copy the app’s credentials into Beacon"), URL: feishu.AppURL(c.at, c.appID, "baseinfo")}}
	}
	return out
}

// Codes of Feishu's that say what is missing for a card to arrive.
const (
	botNotInChat  = "code 230002"
	noAvailabilty = "code 230013"
)

// appSteps is what the app in force needs, said in lang, with what check found; nil when it could not be checked.
func appSteps(lang i18n.Lang, cfg *config.Config, check *channels.AppCheck, stale []string) []AppStep {
	at := func(page string) string { return feishu.AppURL(cfg.Feishu.Domain, cfg.Secrets.FeishuAppID, page) }
	var out []AppStep
	if check != nil {
		if check.Unapproved || len(check.Waiting) > 0 {
			out = append(out, AppStep{ID: "approval", State: "todo", Title: i18n.T(lang, "Have a Feishu administrator approve the app"), URL: at("version")})
		}
		switch {
		case len(check.Missing) > 0:
			out = append(out, AppStep{ID: "permissions", State: "todo", Title: i18n.T(lang, "Give the app %s", strings.Join(check.Missing, ", ")),
				URL: feishu.ScopesURL(cfg.Feishu.Domain, cfg.Secrets.FeishuAppID, check.Missing)})
		case check.Unread != "":
			out = append(out, AppStep{ID: "permissions", State: "unknown", Title: i18n.T(lang, "Check the app’s permissions"), URL: at("auth"), Error: check.Unread})
		case len(out) == 0:
			out = append(out, AppStep{ID: "permissions", State: "done", Title: i18n.T(lang, "The app has its permissions")})
		}
		switch {
		case check.Hears:
			out = append(out, AppStep{ID: "connection", State: "done", Title: i18n.T(lang, "The long connection is up")})
		case check.Listens:
			out = append(out, AppStep{ID: "connection", State: "todo", Title: i18n.T(lang, "Wait for the long connection")})
		}
		switch t := check.Test; {
		case t == nil:
			out = append(out, AppStep{ID: "test", State: "todo", Title: i18n.T(lang, "Send a test card")})
		case t.OK:
			out = append(out, AppStep{ID: "test", State: "done", Title: i18n.T(lang, "A test card arrived")})
		case strings.Contains(t.Error, botNotInChat):
			out = append(out, AppStep{ID: "group", State: "todo", Title: i18n.T(lang, "Add the app to the alert group"), Error: t.Error})
		case strings.Contains(t.Error, noAvailabilty):
			out = append(out, AppStep{ID: "availability", State: "todo", Title: i18n.T(lang, "Add every recipient to the app’s availability"), URL: at("version"), Error: t.Error})
		default:
			out = append(out, AppStep{ID: "test", State: "todo", Title: i18n.T(lang, "Send a test card"), Error: t.Error})
		}
	}
	if !slices.ContainsFunc([]string{"critical", "warning", "info"}, func(severity string) bool { return bridge.TellsBy(cfg, severity, "feishu_app") }) {
		out = append(out, AppStep{ID: "rules", State: "todo", Title: i18n.T(lang, "Choose the Feishu app in the notification rules"), Page: "/notification-rules"})
	}
	if len(stale) > 0 {
		out = append(out, AppStep{ID: "recipients", State: "todo", Title: i18n.T(lang, "Enter new open IDs for %s", strings.Join(stale, i18n.T(lang, ", "))), Page: "/notification-rules"})
	}
	if !slices.ContainsFunc(out, func(x AppStep) bool { return x.ID == "availability" }) {
		out = append(out, AppStep{ID: "availability", State: "optional", Title: i18n.T(lang, "Widen the app’s availability before adding recipients"), URL: at("version")})
	}
	return out
}
