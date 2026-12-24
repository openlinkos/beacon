package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// The webhook and Slack destinations that the settings held before there were notification channels become
// channels before the router handles an alert (channels.TakeOver). Whatever becomes of it, Beacon starts
// and its other channels tell of alerts.
const (
	takeOverAgain   = 3 * time.Second // to the second try, and twice as long to each one after
	takeOverLongest = 5 * time.Minute
	takeOverPatient = 2 * time.Second // how long the router of a new leader waits for the first try at most
)

type takeOver struct {
	mgr    *config.Manager
	log    *slog.Logger
	do     func(context.Context) error
	again  time.Duration // takeOverAgain
	failed atomic.Bool   // it did when last tried, and is tried again
}

func newTakeOver(st *store.Store, key []byte, mgr *config.Manager, log *slog.Logger) (*takeOver, error) {
	ch, err := channels.New(channels.Deps{Store: st, Key: key, Log: log})
	if err != nil {
		return nil, err
	}
	return &takeOver{mgr: mgr, log: log, again: takeOverAgain, do: func(ctx context.Context) error { return ch.TakeOver(ctx, mgr) }}, nil
}

// begin does it, where there is anything to do, and if that fails, again with growing pauses until it is
// done or ctx ends. What it returns is closed after the first try.
func (t *takeOver) begin(ctx context.Context) <-chan struct{} {
	first := make(chan struct{})
	if t.mgr.Older() == nil {
		close(first)
		return first
	}
	go func() {
		wait := t.again
		done := t.try(ctx, wait)
		close(first)
		for !done {
			select {
			case <-ctx.Done():
				t.failed.Store(false) // whoever leads now does it
				return
			case <-time.After(wait):
			}
			_ = t.mgr.Reload() // another instance may have changed the settings
			wait = min(2*wait, takeOverLongest)
			done = t.try(ctx, wait)
		}
	}()
	return first
}

// try does it once, and says whether it is done; next is the pause to the try after this one.
func (t *takeOver) try(ctx context.Context, next time.Duration) bool {
	err := t.do(ctx)
	t.failed.Store(err != nil && ctx.Err() == nil)
	if t.failed.Load() {
		t.log.Error("the older webhook and Slack settings are not notification channels yet, and alerts do not go there; trying again", "err", err, "in", next.String())
	}
	return err == nil
}

// lead is begin for the instance of a pair that has just become the leader, with the settings read again.
// It waits for the first try, but not for long.
func (t *takeOver) lead(ctx context.Context) {
	select {
	case <-t.begin(ctx):
	case <-time.After(takeOverPatient):
	case <-ctx.Done():
	}
}

// notReady is why the notification channels may not reach people, or "".
func (t *takeOver) notReady(ch *channels.Service) string {
	switch {
	case t.failed.Load():
		return bridge.NotTakenOver
	case ch.Behind():
		return bridge.ChannelBehind
	}
	return ""
}
