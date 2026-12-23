//go:build shots

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// planned is a monitor's past as seed.mjs plans it: how long its checks took, and when it was down before the
// first check Beacon itself made. Outages Beacon saw are in its own record and are kept as they are.
type planned struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Severity string  `json:"severity"`
	MS       float64 `json:"ms"`
	Days     int     `json:"days"`
	Outages  []outage
}

type outage struct {
	At      time.Time
	Minutes float64
	Reason  string
	Only    string // the one location that failed, when it was not down
}

func (o outage) covers(t time.Time) bool {
	return !t.Before(o.At) && t.Before(o.At.Add(time.Duration(o.Minutes*float64(time.Minute))))
}

const day = 24 * time.Hour

var places = []struct {
	id, region, network string
	far                 float64
}{{"beacon", "mainland", "", far[1]}, {"tokyo", "overseas", "BGP", far[2]}, {"frankfurt", "overseas", "BGP", far[3]}}

// history writes the checks of the weeks before today into Beacon's database (Beacon is stopped) and VictoriaMetrics.
func history(db, vm, plan string) {
	b, err := os.ReadFile(plan)
	if err != nil {
		log.Fatal(err)
	}
	var monitors []planned
	if err := json.Unmarshal(b, &monitors); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(db)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	have, err := st.MonitorStates()
	if err != nil {
		log.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	states := map[string][]byte{}
	for _, m := range monitors {
		var kept struct {
			Beats  []map[string]any `json:"beats"`
			Events []map[string]any `json:"events"`
		}
		state := map[string]any{}
		_ = json.Unmarshal(have[m.ID], &state)
		_ = json.Unmarshal(have[m.ID], &kept)
		when := func(v map[string]any) time.Time { t, _ := time.Parse(time.RFC3339, fmt.Sprint(v["at"])); return t }
		// the outages Beacon saw, from its own events
		all := slices.Clone(m.Outages)
		for i, e := range kept.Events {
			if e["status"] == "down" {
				o := outage{At: when(e), Minutes: 1e6, Reason: fmt.Sprint(e["reason"])}
				if i+1 < len(kept.Events) {
					o.Minutes = when(kept.Events[i+1]).Sub(o.At).Minutes()
				}
				all = append(all, o)
			}
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(m.ID))
		r := mrand.New(mrand.NewPCG(h.Sum64(), 7))
		phase := r.Float64() * 3
		fails := func(t time.Time, place string) *outage {
			for i := range all {
				if all[i].covers(t) && (all[i].Only == "" || all[i].Only == place) {
					return &all[i]
				}
			}
			return nil
		}
		took := func(t time.Time, far float64) float64 { // busier by day, with an odd slow check
			hour := float64(t.Hour()) + float64(t.Minute())/60
			v := m.MS * (1 + 0.22*math.Sin((hour-3+phase)/12*math.Pi) + 0.1*math.Sin(hour*2.1+phase) + 0.12*r.Float64())
			if r.IntN(70) == 0 {
				v *= 1.5 + r.Float64()
			}
			return v + far*(1+0.06*math.Sin((hour-3+phase)/12*math.Pi)+0.05*math.Sin(hour*1.3+far)+0.06*r.Float64()) // the way there has its hours too
		}
		bucket := func(from time.Time, long time.Duration) map[string]any {
			up, down, sum := 0, 0, 0.0
			for t := from; t.Before(from.Add(long)) && t.Before(now); t = t.Add(time.Minute) {
				if fails(t, "") != nil {
					down++
				} else {
					up++
					sum += took(t, (far[1]+far[2]+far[3])/3)
				}
			}
			return map[string]any{"s": from.Unix(), "u": up, "d": down, "ut": 60 * up, "dt": 60 * down, "l": sum, "n": up}
		}
		var days, hours, beats, events []map[string]any
		for i := m.Days - 1; i >= 0; i-- {
			days = append(days, bucket(now.Truncate(day).Add(-time.Duration(i)*day), day))
		}
		for i := 47; i >= 0; i-- {
			hours = append(hours, bucket(now.Truncate(time.Hour).Add(-time.Duration(i)*time.Hour), time.Hour))
		}
		first := now
		var last []map[string]any // the checks Beacon made since it runs again
		for _, x := range kept.Beats {
			if t := when(x); now.Sub(t) < 20*time.Minute {
				if t.Before(first) {
					first = t
				}
				last = append(last, x)
			}
		}
		for i := 100 - len(last); i > 0; i-- {
			t, p := first.Add(-time.Duration(i)*20*time.Second), places[i%3]
			x := map[string]any{"at": t, "status": "up", "ok": true, "location": p.id, "latency_ms": math.Round(took(t, p.far)*10) / 10}
			if o := fails(t, p.id); o != nil {
				x = map[string]any{"at": t, "status": map[bool]string{true: "down", false: "degraded"}[o.Only == ""], "ok": false, "location": p.id, "reason": o.Reason}
			}
			beats = append(beats, x)
		}
		for _, o := range m.Outages {
			end := o.At.Add(time.Duration(o.Minutes * float64(time.Minute)))
			if o.Only != "" {
				continue
			}
			events = append(events, map[string]any{"at": o.At, "status": "down", "previous": "up", "reason": o.Reason, "locations": []string{"beacon", "tokyo", "frankfurt"}},
				map[string]any{"at": end, "status": "up", "previous": "down", "duration_seconds": o.Minutes * 60})
		}
		events = append(events, kept.Events...)
		slices.SortStableFunc(events, func(a, b map[string]any) int { return when(toJSON(a)).Compare(when(toJSON(b))) })
		state["days"], state["hours"], state["beats"], state["events"] = days, hours, append(beats, last...), events
		state["first_seen"] = now.Add(-time.Duration(m.Days) * day)
		if len(m.Outages) > 0 && len(kept.Events) <= 1 && state["status"] == "up" {
			o := m.Outages[len(m.Outages)-1]
			state["since"] = o.At.Add(time.Duration(o.Minutes * float64(time.Minute)))
		} else if state["status"] == "up" && len(kept.Events) <= 1 {
			state["since"] = state["first_seen"]
		}
		if b, err = json.Marshal(state); err != nil {
			log.Fatal(err)
		}
		states[m.ID] = b
		if m.Type == "push" {
			continue
		}
		var body bytes.Buffer
		enc := json.NewEncoder(&body)
		for _, p := range places {
			labels := func(name string) map[string]string {
				l := map[string]string{"__name__": name, "job": "probe", "service": m.ID, "monitor": m.ID, "severity": m.Severity, "location": p.id, "host": p.id, "region": p.region}
				if p.network != "" {
					l["network"] = p.network
				}
				return l
			}
			var at []int64
			var ok, sec []float64
			for t := now.Add(-time.Duration(m.Days) * day); t.Before(now.Add(-time.Minute)); {
				at = append(at, t.UnixMilli())
				if fails(t, p.id) != nil {
					ok, sec = append(ok, 0), append(sec, 10)
				} else {
					ok, sec = append(ok, 1), append(sec, took(t, p.far)/1000)
				}
				t = t.Add(map[bool]time.Duration{true: time.Minute, false: 2 * time.Minute}[now.Sub(t) < 2*day])
			}
			_ = enc.Encode(map[string]any{"metric": labels("probe_success"), "values": ok, "timestamps": at})
			_ = enc.Encode(map[string]any{"metric": labels("probe_duration_seconds"), "values": sec, "timestamps": at})
		}
		res, err := http.Post(vm+"/api/v1/import", "application/json", &body)
		if err != nil {
			log.Fatal(err)
		}
		_ = res.Body.Close()
	}
	if err := st.PutMonitorStates(states); err != nil {
		log.Fatal(err)
	}
	fmt.Println("the past of", len(states), "monitors is written")
}

// toJSON turns the times in v into what JSON holds.
func toJSON(v map[string]any) map[string]any {
	b, _ := json.Marshal(v)
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	return out
}
