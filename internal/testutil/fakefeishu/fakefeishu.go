// Package fakefeishu is Feishu and Lark for tests: the accounts hosts where an app is created by scanning, and as much
// of the open platform as Beacon calls. What a person does on Feishu's page, a test does with Confirm and Refuse.
package fakefeishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// App is what the person confirmed. Brand is feishu or lark, whose accounts host alone answers the credentials.
type App struct {
	ID, Secret, OpenID, Brand string
}

// DeviceCode is what the flow is asked about with. Whoever has it gets the app's secret, so nothing may show it.
const DeviceCode = "v1:device-code-never-shown"

// Server is the two services at one address.
type Server struct {
	mu     sync.Mutex
	base   string
	poll   func(brand string) (int, any)
	begin  func() (int, any)
	asked  []url.Values // the registration's calls, with the brand they went to
	scopes map[string]int
	refuse map[string]string // the error a card to someone gets, by whom it is for
	cards  []string          // whom cards went to
}

// New starts one. The page it answers waits for Confirm or Refuse.
func New(t testing.TB) *Server {
	s := &Server{}
	s.Again()
	hs := httptest.NewServer(s)
	t.Cleanup(hs.Close)
	s.base = hs.URL
	return s
}

// Again has the next page wait for a person, whatever became of the one before.
func (s *Server) Again() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.poll = func(string) (int, any) {
		return http.StatusBadRequest, map[string]any{"error": "authorization_pending"}
	}
	s.begin = func() (int, any) {
		return http.StatusOK, map[string]any{"device_code": DeviceCode, "user_code": "TEST-CODE", "expires_in": 3600, "interval": 5,
			"verification_uri": "https://open.feishu.cn/page/launcher", "verification_uri_complete": "https://open.feishu.cn/page/launcher?user_code=TEST-CODE"}
	}
	s.scopes, s.refuse = map[string]int{}, map[string]string{}
}

// Address is where the accounts host of a brand is; the open platform is at Open.
func (s *Server) Address(brand string) string { return s.base + "/" + brand }

// Open is the address of the open platform.
func (s *Server) Open() string { return s.base }

// Pause stands for the time between two questions.
func (s *Server) Pause(ctx context.Context, _ time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Millisecond):
		return nil
	}
}

// Confirm has a person create app. Its permissions are what Grant says.
func (s *Server) Confirm(app App) {
	s.Answer(func(brand string) (int, any) {
		user := map[string]any{"open_id": app.OpenID, "tenant_brand": app.Brand}
		if app.Brand != brand {
			return http.StatusOK, map[string]any{"user_info": user}
		}
		return http.StatusOK, map[string]any{"client_id": app.ID, "client_secret": app.Secret, "user_info": user}
	})
}

// Refuse ends the flow with an error of the protocol.
func (s *Server) Refuse(code string) {
	s.Answer(func(string) (int, any) {
		return http.StatusBadRequest, map[string]any{"error": code, "error_description": "said by Feishu"}
	})
}

// Answer has poll answer the questions about the page from now on: a status, and JSON or a string as it is.
func (s *Server) Answer(poll func(brand string) (int, any)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.poll = poll
}

// AnswerBegin has begin answer the requests for a page from now on.
func (s *Server) AnswerBegin(begin func() (int, any)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begin = begin
}

// Grant sets the state of the app's permissions: 1 granted, 2 not.
func (s *Server) Grant(state int, scopes ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range scopes {
		s.scopes[x] = state
	}
}

// Unreach has a card to someone refused, with an error as Feishu writes it: {"code": …, "msg": …}.
func (s *Server) Unreach(whom, answer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse[whom] = answer
}

// Asked are the registration's calls so far, each with the brand it went to under brand.
func (s *Server) Asked() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// Cards are those a card reached so far.
func (s *Server) Cards() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cards)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if brand, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/oauth/v1/app/registration"); ok {
		if r.Method != http.MethodPost || r.ParseForm() != nil {
			http.Error(w, "not the flow's", http.StatusBadRequest)
			return
		}
		q := r.PostForm
		q.Set("brand", brand)
		s.asked = append(s.asked, q)
		switch {
		case q.Get("action") == "begin" && q.Get("archetype") == "PersonalAgent" && q.Get("auth_method") == "client_secret" && q.Get("request_user_info") == "open_id":
			answer(w)(s.begin())
		case q.Get("action") == "poll" && q.Get("device_code") == DeviceCode:
			answer(w)(s.poll(brand))
		default:
			answer(w)(http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		}
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/open-apis/") {
	case "auth/v3/tenant_access_token/internal":
		answer(w)(http.StatusOK, map[string]any{"code": 0, "msg": "ok", "tenant_access_token": "t-1", "expire": 7200})
	case "application/v6/scopes":
		list := []any{}
		for name, state := range s.scopes {
			list = append(list, map[string]any{"scope_name": name, "grant_status": state, "scope_type": "tenant"})
		}
		answer(w)(http.StatusOK, map[string]any{"code": 0, "msg": "success", "data": map[string]any{"scopes": list}})
	case "im/v1/messages":
		var in struct {
			To string `json:"receive_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if no := s.refuse[in.To]; no != "" {
			answer(w)(http.StatusBadRequest, no)
			return
		}
		s.cards = append(s.cards, in.To)
		answer(w)(http.StatusOK, map[string]any{"code": 0, "msg": "success", "data": map[string]any{"message_id": fmt.Sprint("om_", len(s.cards))}})
	default:
		answer(w)(http.StatusNotFound, "no such page")
	}
}

func answer(w http.ResponseWriter) func(status int, v any) {
	return func(status int, v any) {
		if text, ok := v.(string); ok {
			if strings.HasPrefix(text, "{") {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(text))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}
