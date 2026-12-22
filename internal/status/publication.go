package status

import (
	"time"
)

// PublicationNote is an existing incident update the proposed page would newly disclose.
type PublicationNote struct {
	IncidentID, Title string
	Update            Update
}

// Publication holds the newly visible content and the revision the publication must check.
type Publication struct {
	Windows  []Window
	Notes    []PublicationNote
	Revision uint64
}

func listedMaintenance(windows []window, now time.Time) []Window {
	var out []Window
	for _, w := range windows {
		if !w.unlisted && (w.Status != "completed" || now.Sub(w.Ends) <= recent) {
			out = append(out, w.Window)
		}
	}
	return out
}
