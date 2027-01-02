package watch

import (
	"testing"
	"time"
)

const boxDown = "MachineDown box warning"

// collected is the env with machines whose collectors are judged; begin starts a Beacon over the same
// database that judges them too.
type collected struct {
	*env
	machines []Collected
}

func (c *collected) begin() {
	c.start()
	c.w.d.Machines = func() []Collected { return c.machines }
}

// hear lets d pass, judging every five seconds, with the machines named writing every fifteen.
func (c *collected) hear(d time.Duration, machines ...string) {
	for end := c.now.Add(d); c.now.Before(end); {
		c.now = c.now.Add(5 * time.Second)
		if c.now.Second()%15 == 0 {
			for _, m := range machines {
				c.w.HeardMachine(m, c.now)
			}
		}
		c.w.Tick()
	}
}

func TestMachineGoesSilentAndComesBack(t *testing.T) {
	c := &collected{env: newEnv(t, "locations: []\n")}
	c.begin()
	c.hear(5 * time.Minute)
	c.want("no machine has a collector")

	// installed now, with the default interval: down after a minute, three intervals being less
	c.machines = []Collected{{Name: "box", Installed: c.now, Silent: time.Minute}}
	c.hear(10*time.Minute, "box")
	c.want("the machine reports")
	c.hear(55 * time.Second)
	c.want("silent for less than a minute")
	c.hear(10 * time.Second)
	if len(c.out) == 0 {
		t.Fatal("silent for a minute: no alert")
	}
	a := c.out[0]
	if a.Labels["machine"] != "box" || a.Labels["severity"] != "warning" || a.Annotations["summary"] != "Machine box stopped reporting" || !a.Own {
		t.Errorf("the alert: %+v", a)
	}
	c.want("silent for a minute", "+"+boxDown)
	c.hear(5 * time.Minute)
	c.want("it goes on", "+"+boxDown)
	c.hear(30*time.Second, "box")
	if got := c.take(); len(got) == 0 || got[len(got)-1] != "-"+boxDown {
		t.Fatalf("ends when the machine writes again: %v", got)
	}
	c.hear(5*time.Minute, "box")
	c.want("and stays ended")
	if at := c.w.MachineSeen("box"); c.now.Sub(at) < 0 || c.now.Sub(at) >= 15*time.Second {
		t.Errorf("last seen %s, want %s", at, c.now)
	}

	// a longer interval allows a longer silence: three of them
	c.machines = []Collected{{Name: "box", Installed: c.machines[0].Installed, Silent: 15 * time.Minute}}
	c.hear(14 * time.Minute)
	c.want("silent for less than three intervals of five minutes")
	c.hear(time.Minute + 10*time.Second)
	c.want("silent for three intervals", "+"+boxDown)

	// while it is upgraded or removed it is not judged, and the alert ends; afterwards the count begins anew
	c.machines = nil
	c.hear(time.Minute)
	if got := c.take(); len(got) == 0 || got[len(got)-1] != "-"+boxDown {
		t.Fatalf("ends when the collector is worked on: %v", got)
	}
	c.hear(30 * time.Minute)
	c.want("not judged without a collector")
	c.machines = []Collected{{Name: "box", Installed: c.now, Silent: time.Minute}}
	c.hear(55 * time.Second)
	c.want("installed, and a minute has not passed")
	c.hear(10 * time.Second)
	c.want("installed, and never heard for a minute", "+"+boxDown)
}

func TestMachineSilenceOutlivesARestart(t *testing.T) {
	c := &collected{env: newEnv(t, "locations: []\n")}
	c.begin()
	c.machines = []Collected{{Name: "box", Installed: c.now, Silent: time.Minute}, {Name: "web", Installed: c.now, Silent: time.Minute}}
	c.hear(5*time.Minute, "box", "web")
	c.hear(30*time.Second, "web")
	c.want("box silent for half a minute")

	// Beacon is away for an hour: nobody was there to hear the machines, and neither is down for that
	c.now = c.now.Add(time.Hour)
	c.begin()
	if at := c.w.MachineSeen("web"); at.IsZero() {
		t.Error("when a machine was last seen is lost with the restart")
	}
	c.hear(25*time.Second, "web")
	c.want("box silent for less than a minute of Beacon's time")
	c.hear(2*time.Minute, "web")
	c.want("box silent for more, and Beacon has listened long enough", "+"+boxDown)

	// away again with box down: the alert goes on at once
	c.now = c.now.Add(time.Hour)
	c.begin()
	c.hear(10*time.Second, "web")
	c.want("the alert goes on", "+"+boxDown)
	c.hear(30*time.Second, "box", "web")
	if got := c.take(); len(got) == 0 || got[len(got)-1] != "-"+boxDown {
		t.Fatalf("ends when the machine writes: %v", got)
	}
}

// TestRemovedCollectorIsForgotten: once a machine's collector is removed, nothing is kept of when it last
// wrote, also after a restart, and one installed later counts from its own installation.
func TestRemovedCollectorIsForgotten(t *testing.T) {
	c := &collected{env: newEnv(t, "locations: []\n")}
	c.begin()
	c.machines = []Collected{{Name: "box", Installed: c.now, Silent: time.Minute}}
	c.hear(5*time.Minute, "box")
	if c.w.MachineSeen("box").IsZero() {
		t.Fatal("a machine that writes was not seen")
	}

	c.machines = nil // removed: no longer judged, and forgotten
	c.w.ForgetMachine("box")
	if at := c.w.MachineSeen("box"); !at.IsZero() {
		t.Fatalf("a removed collector was last seen at %v", at)
	}
	c.hear(5 * time.Minute)
	c.want("a removed collector is not down")
	c.begin()
	if at := c.w.MachineSeen("box"); !at.IsZero() {
		t.Fatalf("after a restart a removed collector was last seen at %v", at)
	}
	c.hear(5 * time.Minute) // Beacon has listened long enough to judge
	c.want("still not down")

	c.machines = []Collected{{Name: "box", Installed: c.now, Silent: time.Minute}}
	c.hear(55 * time.Second)
	c.want("installed again, and silent for less than a minute")
	c.hear(10 * time.Second)
	c.want("installed again, and never heard for a minute", "+"+boxDown)
}
