package gateway

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Screenshots of pages, from the probes that check them in a browser (targets.ScreenshotPath). The
// location is the probe token's, whatever the request says; the monitor must be one that location
// checks in a browser (Deps.Screenshots says, and keeps it). A screenshot is a JPEG of at most
// probe.MaxScreenshot, of a check made within the last hour; a location sends at most
// screenshotLimit of them a minute.

// ErrNotChecked is Deps.Screenshots' refusal of a screenshot of a monitor the location does not check
// in a browser.
var ErrNotChecked = errors.New("this location does not check the monitor in a browser")

const (
	screenshotLimit  = 30
	screenshotWindow = time.Minute
	screenshotMaxAge = time.Hour
)

// reasonWord is a failure reason as a probe sends it: a lower-case word.
var reasonWord = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func (g *gateway) screenshot(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.refuseStandby(w) {
		return
	}
	_, l, ok := g.active(w, t)
	if !ok {
		return
	}
	q := r.URL.Query()
	now := g.Now()
	shot := store.Screenshot{Monitor: q.Get(targets.ScreenshotMonitor), Location: l.ID, Kind: store.ScreenshotSuccess, Received: now}
	ms, err := strconv.ParseInt(q.Get(targets.ScreenshotAt), 10, 64)
	shot.At = time.UnixMilli(ms).UTC()
	status, statusErr := strconv.Atoi(q.Get(targets.ScreenshotStatus))
	switch {
	case !monitor.ValidID(shot.Monitor):
		fail(w, http.StatusBadRequest, "bad_input", "monitor is the id of the monitor the screenshot is of")
		return
	case err != nil || shot.At.After(now.Add(5*time.Minute)) || shot.At.Before(now.Add(-screenshotMaxAge)):
		fail(w, http.StatusBadRequest, "bad_input", "at is when the check was made, in unix milliseconds, within the last hour")
		return
	case q.Get(targets.ScreenshotStatus) != "" && (statusErr != nil || status < 100 || status > 599):
		fail(w, http.StatusBadRequest, "bad_input", "status is the page's HTTP status")
		return
	}
	switch q.Get(targets.ScreenshotOK) {
	case "1":
	case "0":
		shot.Kind, shot.Reason = store.ScreenshotFailure, q.Get(targets.ScreenshotReason)
		if !reasonWord.MatchString(shot.Reason) {
			fail(w, http.StatusBadRequest, "bad_input", "reason is why the check failed, as its probe_failure_info says")
			return
		}
	default:
		fail(w, http.StatusBadRequest, "bad_input", "ok is 1 for a check that passed, 0 for one that failed")
		return
	}
	shot.HTTPStatus = status
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "image/jpeg" {
		fail(w, http.StatusUnsupportedMediaType, "screenshot.type", "a screenshot is a JPEG, sent as image/jpeg")
		return
	}
	if !g.shotRate.allow(l.ID, now, screenshotLimit, screenshotWindow) {
		w.Header().Set("Retry-After", strconv.Itoa(int(screenshotWindow.Seconds())))
		fail(w, http.StatusTooManyRequests, "screenshot.too_many", "the location sent more than "+strconv.Itoa(screenshotLimit)+" screenshots this minute")
		return
	}
	body, err := readBody(w, r, probe.MaxScreenshot)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "screenshot.too_large", "a screenshot holds at most "+strconv.Itoa(probe.MaxScreenshot>>10)+" KiB")
		return
	case err != nil:
		fail(w, http.StatusBadRequest, "bad_input", "the body could not be read: "+err.Error())
		return
	case !bytes.HasPrefix(body, []byte{0xFF, 0xD8, 0xFF}):
		fail(w, http.StatusUnsupportedMediaType, "screenshot.type", "a screenshot is a JPEG, sent as image/jpeg")
		return
	}
	shot.Data = body
	switch err := g.Screenshots(shot); {
	case errors.Is(err, ErrNotChecked):
		fail(w, http.StatusBadRequest, "screenshot.not_checked", "location "+l.ID+" does not check monitor "+shot.Monitor+" in a browser")
		return
	case err != nil:
		if g.Log != nil {
			g.Log.Error("a screenshot could not be kept", "location", l.ID, "monitor", shot.Monitor, "err", err)
		}
		fail(w, http.StatusServiceUnavailable, "upstream", "the screenshot could not be kept")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
