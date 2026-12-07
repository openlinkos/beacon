package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
	srv.Close()
	for _, err := range []error{
		func() error { _, err := c.GetUpdates(ctx, 0, 0); return err }(),
		c.AnswerCallbackQuery(ctx, "q", "Acknowledged", false),
	} {
		if err == nil || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("unreachable: %v", err)
		}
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
