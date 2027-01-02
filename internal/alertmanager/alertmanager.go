// Package alertmanager holds alerts, alert groups and silences in Alertmanager's formats. The service
// replaced Alertmanager (see the router package) but keeps its formats: rule engines post alerts in its
// API v2 form, and the bridge takes groups the way its webhook delivered them.
package alertmanager

import "time"

// Webhook is an alert group as Alertmanager's webhook delivered it (version 4).
type Webhook struct {
	Version           string            `json:"version"`
	GroupKey          string            `json:"groupKey"`
	TruncatedAlerts   int               `json:"truncatedAlerts"`
	Status            string            `json:"status"` // firing or resolved
	Receiver          string            `json:"receiver"`
	GroupLabels       map[string]string `json:"groupLabels"`
	CommonLabels      map[string]string `json:"commonLabels"`
	CommonAnnotations map[string]string `json:"commonAnnotations"`
	ExternalURL       string            `json:"externalURL"`
	Alerts            []Alert           `json:"alerts"`
	// Inhibited is Beacon's own: the group's firing alerts that an inhibit rule mutes now, each with the alert
	// that inhibits it. They are not among Alerts, unless nobody is told of the group at all.
	Inhibited []Inhibited `json:"inhibited,omitempty"`
}

// Inhibited is a firing alert that another firing alert inhibits: By, in the group ByGroup (its key).
type Inhibited struct {
	Alert   Alert  `json:"alert"`
	By      Alert  `json:"by"`
	ByGroup string `json:"byGroup,omitempty"`
}

// AlertStatus is a firing alert as the router holds it, with what mutes it, as Alertmanager's GET
// /api/v2/alerts answers: State is active, or suppressed when a silence (SilencedBy, their ids) or another
// alert (InhibitedBy, their fingerprints) mutes it.
type AlertStatus struct {
	Alert
	GroupKey    string   `json:"groupKey"`
	State       string   `json:"state"`
	SilencedBy  []string `json:"silencedBy"`
	InhibitedBy []string `json:"inhibitedBy"`
}

// Alert is one alert in a group.
type Alert struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Fingerprint  string            `json:"fingerprint"`
}

// Matcher is a label matcher.
type Matcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual bool   `json:"isEqual"`
}

// Silence is a silence as the API lists it.
type Silence struct {
	ID        string    `json:"id"`
	Matchers  []Matcher `json:"matchers"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	CreatedBy string    `json:"createdBy"`
	Comment   string    `json:"comment"`
	Status    struct {
		State string `json:"state"` // active, pending, expired
	} `json:"status"`
	// UntilResolved is Beacon's own: the id of the alert group whose end ends the silence, EndsAt being the
	// latest it lasts. Empty for one that lasts a set time.
	UntilResolved string `json:"untilResolved,omitempty"`
	// UntilEnded is Beacon's own: the silence lasts until somebody ends it, and EndsAt is the year 9999.
	UntilEnded bool `json:"untilEnded,omitempty"`
	// RecordOnly is Beacon's own: a standalone token made it, so it is listed and mutes nothing.
	RecordOnly bool `json:"recordOnly,omitempty"`
	// Covers is Beacon's own: how many firing alerts its matchers cover now; none on one that has ended.
	Covers *int `json:"covers,omitempty"`
}
