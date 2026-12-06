package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/version"
)

// Screenshots of pages checked in a browser, sent to the gateway as evidence (targets.ScreenshotPath).
// The agent asks the browser for one when it is news, not on every check: when a page fails after
// passing, then every failureShotEvery while it keeps failing; when it passes after failing, then every
// successShotEvery, so that people can compare with how the page looks when it works. A screenshot is
// sent once, at once; when the gateway cannot take it, it is not kept.

var (
	failureShotEvery = 5 * time.Minute
	successShotEvery = time.Hour
	shotsMissing     = time.Hour // a gateway without the route is sent none for this long
)

// shotState is what the agent remembers of a page's checks for its screenshots.
type shotState struct {
	failed               bool      // its last check failed
	failureAt, successAt time.Time // when a screenshot of each was last taken by the gateway
}

// shots keeps the screenshots' state of every page the agent checks in a browser.
type shots struct {
	mu      sync.Mutex
	state   map[string]*shotState // by jobKey
	missing time.Time             // until when the gateway is taken to lack the route
	failing bool                  // the last send failed (logged once until one goes through)
}

// policy is which checks of the job now should keep a screenshot.
func (s *shots) policy(key string, now time.Time) probe.Screenshots {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Before(s.missing) {
		return probe.Screenshots{}
	}
	st := s.state[key]
	if st == nil {
		return probe.Screenshots{Failure: true, Success: true}
	}
	return probe.Screenshots{
		Failure: !st.failed || now.Sub(st.failureAt) >= failureShotEvery,
		Success: st.failed || now.Sub(st.successAt) >= successShotEvery,
	}
}

// checked notes a check's outcome, and whether the gateway took its screenshot.
func (s *shots) checked(key string, ok, sent bool, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == nil {
		s.state = map[string]*shotState{}
	}
	st := s.state[key]
	if st == nil {
		st = &shotState{}
		s.state[key] = st
	}
	st.failed = !ok
	switch {
	case sent && ok:
		st.successAt = at
	case sent:
		st.failureAt = at
	}
}

// forget drops the state of the jobs no longer checked.
func (s *shots) forget(keep map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.state {
		if !keep[k] {
			delete(s.state, k)
		}
	}
}

// sendScreenshots sends the screenshots of the jobs' results, and notes each browser check's outcome.
func (a *Agent) sendScreenshots(ctx context.Context, jobs []job, results []probe.Result, at time.Time) {
	for i, j := range jobs {
		m := a.module(j.labels["module"])
		if m == nil || m.Prober != "browser" {
			continue
		}
		r := &results[i]
		key := jobKey(targets.Group{Labels: j.labels}, j.target)
		sent := false
		if r.Screenshot != nil {
			sent = a.sendScreenshot(ctx, j, *r, at)
			r.Screenshot = nil // what is not kept costs no memory past here
		}
		a.shots.checked(key, r.Success, sent, at)
	}
}

// sendScreenshot posts one screenshot and reports whether the gateway took it.
func (a *Agent) sendScreenshot(ctx context.Context, j job, r probe.Result, at time.Time) bool {
	monitor := j.labels["monitor"]
	if monitor == "" {
		return false
	}
	q := url.Values{targets.ScreenshotMonitor: {monitor}, targets.ScreenshotAt: {strconv.FormatInt(at.UnixMilli(), 10)}, targets.ScreenshotOK: {"1"}}
	if !r.Success {
		q.Set(targets.ScreenshotOK, "0")
		q.Set(targets.ScreenshotReason, r.Reason)
	}
	for _, s := range r.Samples {
		if s.Name == "probe_http_status_code" && s.Value > 0 {
			q.Set(targets.ScreenshotStatus, strconv.Itoa(int(s.Value)))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Gateway+targets.ScreenshotPath+"?"+q.Encode(), bytes.NewReader(r.Screenshot))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	req.Header.Set("Content-Type", "image/jpeg")
	req.Header.Set("User-Agent", "beacon-probe/"+version.Version)
	resp, err := a.cfg.HTTP.Do(req)
	if err != nil {
		a.shotFailed(monitor, err.Error())
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusNotFound: // an older gateway; it refuses a screenshot itself with 400
		a.shots.mu.Lock()
		a.shots.missing = a.cfg.Now().Add(shotsMissing)
		a.shots.mu.Unlock()
		a.cfg.Log.Info("the gateway takes no screenshots; sending none for an hour")
		return false
	case resp.StatusCode/100 != 2:
		a.shotFailed(monitor, resp.Status+" "+strings.TrimSpace(string(body)))
		return false
	}
	a.shots.mu.Lock()
	recovered := a.shots.failing
	a.shots.failing = false
	a.shots.mu.Unlock()
	if recovered {
		a.cfg.Log.Info("the gateway takes screenshots again")
	}
	return true
}

// shotFailed logs a screenshot the gateway did not take, once until one goes through.
func (a *Agent) shotFailed(monitor, why string) {
	a.shots.mu.Lock()
	first := !a.shots.failing
	a.shots.failing = true
	a.shots.mu.Unlock()
	if first {
		a.cfg.Log.Warn("cannot send a screenshot to the gateway; it is not kept", "monitor", monitor, "err", why)
	}
}
