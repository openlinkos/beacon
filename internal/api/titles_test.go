package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/i18n"
)

// An alert of Beacon's own rules is titled in the language the client asks for, with what its rule wrote
// beside it, and found by either; its id and its labels are the same for every reader.
func TestTitlesInTheReadersLanguage(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	const wrote = "Probe location edge-2 has sent no results for 10 minutes"
	labels := map[string]string{"alertname": "ProbeLocationDown", "service": "probe-edge-2", "location": "edge-2", "severity": "warning"}
	if err := e.Bridge.HandleWebhook(t.Context(), alertmanager.Webhook{GroupKey: "down", Status: "firing", GroupLabels: map[string]string{"alertname": "ProbeLocationDown", "service": "probe-edge-2"},
		CommonLabels: labels, CommonAnnotations: map[string]string{"summary": wrote},
		Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "f", Labels: labels, StartsAt: time.Now()}}}); err != nil {
		t.Fatal(err)
	}
	read := e.Token(t, "reader", "status:read")
	id := ""
	for language, l := range map[string]i18n.Lang{"zh-CN,zh;q=0.9": i18n.ZH, "en-GB": i18n.EN} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, c.srv.URL+"/api/v1/alerts?q=has+sent+no+results", nil)
		req.Header.Set("Authorization", "Bearer "+read)
		req.Header.Set("Accept-Language", language)
		resp, err := c.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Alerts []struct {
				ID, Title   string
				Labels      map[string]string
				Annotations map[string]string
			}
		}
		err = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if err != nil || len(out.Alerts) != 1 {
			t.Fatalf("%s: %v %+v", language, err, out)
		}
		a := out.Alerts[0]
		if want := i18n.T(l, "Probe location {location} stopped reporting"); a.Title != strings.ReplaceAll(want, "{location}", "edge-2") || a.Annotations["summary"] != wrote || a.Labels["alertname"] != "ProbeLocationDown" {
			t.Errorf("%s: %+v, want %q", language, a, want)
		}
		if id != "" && a.ID != id {
			t.Errorf("%s: another id: %s, %s", language, a.ID, id)
		}
		id = a.ID
	}
}
