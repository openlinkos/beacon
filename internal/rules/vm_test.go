package rules

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/vm"
)

// These tests need a VictoriaMetrics of the version deploy/compose.yaml runs, started with its default
// flags, and name it in BEACON_TEST_VM (http://127.0.0.1:8428); without it they are skipped.
func realVM(t *testing.T) *vm.Client {
	t.Helper()
	u := os.Getenv("BEACON_TEST_VM")
	if u == "" {
		t.Skip("BEACON_TEST_VM names no VictoriaMetrics")
	}
	return vm.New(u, nil)
}

func fresh(c *vm.Client) func(ctx context.Context, expr string, at time.Time, filters []string) ([]vm.Sample, error) {
	return func(ctx context.Context, expr string, at time.Time, filters []string) ([]vm.Sample, error) {
		return c.QueryOpts(ctx, expr, at, vm.Opts{Filters: filters, Fresh: true, NoCache: true})
	}
}

// VictoriaMetrics takes every built-in rule's expression, and the query of the no-data alert.
func TestBuiltinRulesEvaluate(t *testing.T) {
	c := realVM(t)
	for _, r := range Builtin() {
		if _, err := c.QueryOpts(context.Background(), r.Expr, time.Now(), vm.Opts{Fresh: true, Filters: []string{HostFilter([]string{"web-1", "db.2"})}}); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
		metrics, _, _ := Scan(r.Expr)
		for _, byHost := range []bool{false, true} {
			if _, err := c.QueryOpts(context.Background(), presence(metrics, byHost), time.Now(), vm.Opts{Fresh: true}); err != nil {
				t.Errorf("%s: its no-data query: %v", r.ID, err)
			}
		}
	}
	if _, err := c.QueryOpts(context.Background(), "sum((", time.Now(), vm.Opts{}); !vm.Refused(err) {
		t.Errorf("a broken expression: %v, want a refusal", err)
	}
}

// The no-data query tells the metrics that have series from those that have none, by host too.
func TestPresenceQuery(t *testing.T) {
	c := realVM(t)
	name := fmt.Sprintf("presence_%d", time.Now().UnixNano())
	text := fmt.Sprintf("%s_a{host=\"web-1\"} 1 %d\n%s_a{host=\"web-2\"} 1 %d\n%s_b{host=\"web-1\"} 1 %d\n", name, time.Now().UnixMilli(), name, time.Now().UnixMilli(), name, time.Now().UnixMilli())
	if err := c.Import(context.Background(), []byte(text)); err != nil {
		t.Fatal(err)
	}
	var got []string
	for range 100 {
		samples, err := c.QueryOpts(context.Background(), presence([]string{name + "_a", name + "_b", name + "_c"}, true), time.Now(), vm.Opts{Fresh: true})
		if err != nil {
			t.Fatal(err)
		}
		got = nil
		for _, s := range samples {
			got = append(got, strings.TrimPrefix(s.Labels["__name__"], name)+"@"+s.Labels["host"])
		}
		slices.Sort(got)
		if len(got) == 3 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !slices.Equal(got, []string{"_a@web-1", "_a@web-2", "_b@web-1"}) {
		t.Fatalf("present: %v", got)
	}
}

// From a sample's arrival to the rule firing, with a rule evaluated every 5 seconds and VictoriaMetrics as
// it is installed: the time is logged, and held under 15 seconds. Without vm.Opts.Fresh it is more than 30.
func TestTimeToFire(t *testing.T) {
	c := realVM(t)
	name := fmt.Sprintf("fire_%d", time.Now().UnixNano())
	push := func(v int) {
		text := fmt.Sprintf("%s{host=\"web-1\"} %d %d\n", name, v, time.Now().UnixMilli())
		if err := c.Import(context.Background(), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	r := Rule{ID: "fire", Name: "Fire", Expr: name + " > 90", Interval: Duration(5 * time.Second)}
	r.Normalize()
	var mu sync.Mutex
	var fired time.Time
	e := New(Deps{Rules: func() []Rule { return []Rule{r} }, Query: fresh(c), Post: func(_ string, alerts []router.Postable) error {
		mu.Lock()
		defer mu.Unlock()
		if fired.IsZero() && len(alerts) > 0 {
			fired = time.Now()
		}
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	// the series exists, as a machine's does: the collector has been writing it every 5 seconds
	for range 4 {
		push(10)
		time.Sleep(5 * time.Second)
	}
	var took []time.Duration
	for range 3 {
		mu.Lock()
		fired = time.Time{}
		mu.Unlock()
		began := time.Now()
		push(99)
		for {
			mu.Lock()
			at := fired
			mu.Unlock()
			if !at.IsZero() {
				took = append(took, at.Sub(began).Round(100*time.Millisecond))
				break
			}
			if time.Since(began) > 40*time.Second {
				t.Fatalf("not fired 40 seconds after the sample arrived (before: %v)", took)
			}
			time.Sleep(50 * time.Millisecond)
		}
		push(10) // and back, for the next round
		time.Sleep(11 * time.Second)
	}
	t.Logf("from the sample's arrival to the rule firing, at an evaluation interval of 5s: %v", took)
	if slices.Max(took) > 15*time.Second {
		t.Errorf("it took %v", took)
	}
}
