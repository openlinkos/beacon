package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/ports"
)

const token = "123456:secret-token"

// No error holds the token, which is in every address the client calls.
func TestErrorsNeverHoldTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
			return
		}
		_, _ = io.WriteString(w, `<html>a proxy's page</html>`)
	}))
	defer srv.Close()
	ctx := context.Background()
	c := &Client{API: srv.URL, Token: token}
	_, err := c.SendMessage(ctx, "-100", "hello", [][]Button{{{Text: "Acknowledge", Data: "beacon:ack:g:e"}}})
	var e *Error
	if !errors.As(err, &e) || e.Code != 400 || e.Description != "Bad Request: chat not found" {
		t.Errorf("a refusal: %v", err)
	}
	if _, err := c.WebhookSet(ctx); err == nil || strings.Contains(err.Error(), token) {
		t.Errorf("not the Bot API: %v", err)
	}
	c.API = "http://" + ports.Refusing(t)
	for _, err := range []error{
		func() error { _, err := c.GetUpdates(ctx, 0, 0); return err }(),
		c.AnswerCallbackQuery(ctx, "q", "Acknowledged", false),
	} {
		if err == nil || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("unreachable: %v", err)
		}
	}
}

// A poll that fails is tried again after a pause, from the offset reached, and the press then handled.
func TestPollerComesBackAfterAFailure(t *testing.T) {
	var mu sync.Mutex
	polls := 0
	var offsets []float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/getWebhookInfo"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"url":""}}`)
		case polls == 0:
			polls++
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":502,"description":"Bad Gateway"}`)
		default:
			polls++
			offsets = append(offsets, in["offset"].(float64))
			if len(offsets) == 1 {
				_, _ = io.WriteString(w, `{"ok":true,"result":[{"update_id":7,"callback_query":{"id":"q","from":{"id":1001},"data":"beacon:ack:g:e"}}]}`)
				return
			}
			time.Sleep(20 * time.Millisecond)
			_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	pressed := make(chan CallbackQuery, 1)
	var states []string
	p := &Poller{Client: &Client{API: srv.URL, Token: token}, Timings: Timings{Wait: time.Second, RetryFirst: 10 * time.Millisecond},
		Press: func(_ context.Context, q CallbackQuery) { pressed <- q },
		State: func(s string, err error) {
			mu.Lock()
			defer mu.Unlock()
			states = append(states, s)
			if err != nil && strings.Contains(err.Error(), token) {
				t.Errorf("an error with the token: %v", err)
			}
		}}
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	q := <-pressed
	again := func() bool { mu.Lock(); defer mu.Unlock(); return len(offsets) > 1 }
	for limit := time.Now().Add(30 * time.Second); !again() && time.Now().Before(limit); time.Sleep(time.Millisecond) {
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	if q.From.ID != 1001 || q.Data != "beacon:ack:g:e" || len(states) < 2 || states[0] != Failing || states[1] != Listening {
		t.Errorf("press %+v, states %v", q, states)
	}
	if len(offsets) < 2 || offsets[0] != 0 || offsets[1] != 8 {
		t.Errorf("offsets: %v", offsets)
	}
}

func TestEditingWhatIsThereAlreadyIsNoError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified: specified new message content and reply markup are exactly the same"}`)
	}))
	defer srv.Close()
	if err := (&Client{API: srv.URL, Token: token}).EditMessageText(context.Background(), -100, 42, "same", nil); err != nil {
		t.Error(err)
	}
}
