package bridge

import (
	"net/url"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Screenshots of monitors' pages, as the probes' browsers saw them (store.Screenshot): what a monitor's
// page, get_monitor, an alert's evidence and the timeline say of them, and where each one's image is
// read (status:read).

// ScreenshotView is a kept screenshot without its image: whose page, from which location, of a failed
// check or a passed one (Kind), when, why it failed and the page's status, and URL, where its JPEG is
// read with a status:read credential.
type ScreenshotView struct {
	Monitor    string    `json:"monitor"`
	Location   string    `json:"location"`
	Kind       string    `json:"kind"`
	At         time.Time `json:"at"`
	Reason     string    `json:"reason,omitempty"`
	HTTPStatus int       `json:"http_status,omitempty"`
	Size       int       `json:"size"`
	URL        string    `json:"url"`
}

// ScreenshotPath is the REST route of a screenshot's image.
func ScreenshotPath(monitor, location, kind string) string {
	return "/api/v1/monitors/" + url.PathEscape(monitor) + "/screenshots/" + url.PathEscape(location) + "/" + url.PathEscape(kind)
}

func (b *Bridge) screenshotView(s store.Screenshot) ScreenshotView {
	return ScreenshotView{Monitor: s.Monitor, Location: s.Location, Kind: s.Kind, At: s.At, Reason: cleanLine(s.Reason), HTTPStatus: s.HTTPStatus,
		Size: s.Size, URL: b.apiURL(ScreenshotPath(s.Monitor, s.Location, s.Kind))}
}

// Screenshots are the screenshots kept of the monitors, by monitor, location and kind.
func (b *Bridge) Screenshots(monitors ...string) []ScreenshotView {
	if len(monitors) == 0 {
		return []ScreenshotView{}
	}
	out := []ScreenshotView{}
	for _, s := range b.d.Store.Screenshots(monitors...) {
		out = append(out, b.screenshotView(s))
	}
	return out
}

// screenshotsIn are the screenshots of the monitors taken within w, the oldest first; every monitor's
// when monitors is nil.
func (b *Bridge) screenshotsIn(monitors []string, w Window) []ScreenshotView {
	var shots []store.Screenshot
	if monitors == nil {
		shots = b.d.Store.Screenshots()
	} else if len(monitors) > 0 {
		shots = b.d.Store.Screenshots(monitors...)
	}
	out := []ScreenshotView{}
	for _, s := range shots {
		if !s.At.Before(w.From) && !s.At.After(w.To) {
			out = append(out, b.screenshotView(s))
		}
	}
	slices.SortStableFunc(out, func(x, y ScreenshotView) int { return x.At.Compare(y.At) })
	return out
}

// ScreenshotImage is a kept screenshot with its image.
func (b *Bridge) ScreenshotImage(monitor, location, kind string) (store.Screenshot, bool) {
	return b.d.Store.ScreenshotImage(monitor, location, kind)
}
