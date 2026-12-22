package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Screenshots of monitors' pages, as the probes' browsers saw them, beside the monitors' state: for each
// monitor and probe location, the latest of a check that failed and of one that passed. A newer one
// takes an older one's place, so what is kept stays bounded by the monitors and locations; those of
// monitors and locations that no longer check in a browser, and those older than ScreenshotsKept, are
// pruned (PruneScreenshots).
var (
	bucketScreenshots    = []byte("screenshots")     // their descriptions, by key
	bucketScreenshotData = []byte("screenshot-data") // the images, by the same key
)

// The kinds of screenshot kept: of the latest failed check, and of the latest passed one.
const (
	ScreenshotFailure = "failure"
	ScreenshotSuccess = "success"
)

// ScreenshotsKept is how long a screenshot is kept when no newer one takes its place.
const ScreenshotsKept = 30 * 24 * time.Hour

// Screenshot is what a probe location's browser saw of a monitor's page at one check: when, whether it
// passed (Kind), why it failed and the page's status, when it had one. Data is the JPEG, read only by
// ScreenshotImage.
type Screenshot struct {
	Monitor    string    `json:"monitor"`
	Location   string    `json:"location"`
	Kind       string    `json:"kind"`
	At         time.Time `json:"at"`
	Reason     string    `json:"reason,omitempty"`
	HTTPStatus int       `json:"http_status,omitempty"`
	Size       int       `json:"size"`
	Received   time.Time `json:"received"`
	Data       []byte    `json:"-"`
}

func screenshotKey(monitor, location, kind string) []byte {
	return []byte(monitor + "\x00" + location + "\x00" + kind)
}

// PutScreenshot keeps s in place of the one of its monitor, location and kind, unless that one is as new
// or newer; it reports whether s was kept.
func (s *Store) PutScreenshot(shot Screenshot) (bool, error) {
	if shot.Monitor == "" || shot.Location == "" || (shot.Kind != ScreenshotFailure && shot.Kind != ScreenshotSuccess) ||
		strings.Contains(shot.Monitor+shot.Location, "\x00") {
		return false, errors.New("a screenshot names its monitor, location and kind")
	}
	shot.Size = len(shot.Data)
	key := screenshotKey(shot.Monitor, shot.Location, shot.Kind)
	meta, err := json.Marshal(shot)
	if err != nil {
		return false, err
	}
	kept := false
	err = s.db.Update(func(tx kv.Tx) error {
		if b := tx.Get(bucketScreenshots, key); b != nil {
			var old Screenshot
			if json.Unmarshal(b, &old) == nil && !shot.At.After(old.At) {
				return nil
			}
		}
		if err := tx.Put(bucketScreenshotData, key, shot.Data); err != nil {
			return err
		}
		kept = true
		return tx.Put(bucketScreenshots, key, meta)
	})
	return kept && err == nil, err
}

// Screenshots are the screenshots kept of the monitors (every monitor's when none is named), without
// their images, by monitor, location and kind.
func (s *Store) Screenshots(monitors ...string) []Screenshot {
	var out []Screenshot
	_ = s.db.View(func(tx kv.Tx) error {
		read := func(r kv.Range) {
			tx.Range(bucketScreenshots, r, func(_, v []byte) bool {
				var shot Screenshot
				if json.Unmarshal(v, &shot) == nil {
					out = append(out, shot)
				}
				return true
			})
		}
		if len(monitors) == 0 {
			read(kv.Range{})
			return nil
		}
		for _, m := range monitors {
			read(kv.Range{Prefix: []byte(m + "\x00")})
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Screenshot) int {
		return strings.Compare(a.Monitor+"\x00"+a.Location+"\x00"+a.Kind, b.Monitor+"\x00"+b.Location+"\x00"+b.Kind)
	})
	return out
}

// ScreenshotImage is a kept screenshot with its image.
func (s *Store) ScreenshotImage(monitor, location, kind string) (Screenshot, bool) {
	var shot Screenshot
	found := false
	key := screenshotKey(monitor, location, kind)
	_ = s.db.View(func(tx kv.Tx) error {
		b := tx.Get(bucketScreenshots, key)
		data := tx.Get(bucketScreenshotData, key)
		if b == nil || data == nil {
			return nil
		}
		if err := json.Unmarshal(b, &shot); err != nil {
			return err
		}
		shot.Data, found = append([]byte(nil), data...), true
		return nil
	})
	return shot, found
}

// PruneScreenshots removes the screenshots that keep says no longer belong (a monitor gone, or no longer
// checked in a browser from that location), and those taken before before. It reports how many went.
func (s *Store) PruneScreenshots(keep func(monitor, location string) bool, before time.Time) (int, error) {
	var gone [][]byte
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketScreenshots, kv.Range{}, func(k, v []byte) bool {
			var shot Screenshot
			if json.Unmarshal(v, &shot) != nil || shot.At.Before(before) || keep != nil && !keep(shot.Monitor, shot.Location) {
				gone = append(gone, append([]byte(nil), k...))
			}
			return true
		})
		return nil
	})
	if len(gone) == 0 {
		return 0, nil
	}
	err := s.db.Update(func(tx kv.Tx) error {
		for _, k := range gone {
			if err := tx.Delete(bucketScreenshots, k); err != nil {
				return err
			}
			if err := tx.Delete(bucketScreenshotData, k); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return s.deleted(len(gone), nil)
}
