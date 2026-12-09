package monitor

import "testing"

// TestMoreGames: the game protocols added with the seventh probe protocol compile to modules of it, so
// that an older probe is not given them; Minecraft Java and Source stay of the fifth.
func TestMoreGames(t *testing.T) {
	for proto, want := range map[string]int{" Bedrock ": 7, "quake3": 7, "FiveM": 7, "minecraft": 5, "source": 5} {
		m := Monitor{ID: "g", Type: TypeGame, Target: "play.example.com", Game: &Game{Protocol: proto}, Interval: 60, Timeout: 20, Severity: "critical"}
		m.Normalize()
		if err := m.Check(Known{}); err != nil {
			t.Errorf("%s: %v", proto, err)
			continue
		}
		mod, err := m.Module()
		if err != nil || mod.Protocol() != want || mod.Game.Protocol != m.Game.Protocol {
			t.Errorf("%s: %+v %v, protocol %d", proto, mod, err, mod.Protocol())
		}
	}
}
