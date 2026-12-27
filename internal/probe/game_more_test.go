package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// The game protocols of the seventh probe protocol against fake servers: Minecraft Bedrock and id Tech 3
// over UDP, FiveM over HTTP.

// fakeBedrock answers an unconnected ping as a Bedrock server does, with id as its server id.
func fakeBedrock(id string) func([]byte) [][]byte {
	return func(req []byte) [][]byte {
		if len(req) != 33 || req[0] != raknetUnconnectedPing || !bytes.Equal(req[9:25], raknetMagic) {
			return nil
		}
		pong := append([]byte{raknetUnconnectedPong}, req[1:9]...) // the ping's time, echoed
		pong = binary.BigEndian.AppendUint64(pong, 0x1122334455667788)
		pong = append(pong, raknetMagic...)
		pong = binary.BigEndian.AppendUint16(pong, uint16(len(id)))
		return [][]byte{append(pong, id...)}
	}
}

// fakeQuake3 answers getstatus as an id Tech 3 server does, with its settings and players.
func fakeQuake3(settings string, players ...string) func([]byte) [][]byte {
	return func(req []byte) [][]byte {
		if !bytes.Equal(req, q3Request) {
			return nil
		}
		out := append(bytes.Clone(q3Prefix), "statusResponse\n"+settings+"\n"...)
		for _, p := range players {
			out = append(out, p+"\n"...)
		}
		return [][]byte{out}
	}
}

func TestGameBedrock(t *testing.T) {
	p := &Prober{}
	m := Module{Prober: "game", Game: GameModule{Protocol: "bedrock"}}
	if m.check() != nil || m.Protocol() != 7 {
		t.Fatalf("a bedrock module is of protocol 7: %d", m.Protocol())
	}
	r := runService(t, p, m, serveUDP(t, fakeBedrock("MCPE;Dedicated Server;766;1.21.50;7;30;13253860892328930865;Bedrock level;Survival;1;19132;19133;")))
	wantReason(t, "bedrock", r, "")
	if n, _ := sampleValue(r, "probe_game_players"); n != 7 {
		t.Errorf("players: %v", r.Samples)
	}
	if n, _ := sampleValue(r, "probe_game_max_players"); n != 30 {
		t.Errorf("max players: %v", r.Samples)
	}
	wantReason(t, "Education edition", runService(t, p, m, serveUDP(t, fakeBedrock("MCEE;Class;766;1.21.50;1;10;1;x;Creative;1;19132;19133;"))), "")
	wantReason(t, "another id", runService(t, p, m, serveUDP(t, fakeBedrock("JAVA;A server;1;2;3;4"))), ReasonProtocol)
	wantReason(t, "no players", runService(t, p, m, serveUDP(t, fakeBedrock("MCPE;A server;766;1.21.50;many;30"))), ReasonProtocol)
	wantReason(t, "an id cut short", runService(t, p, m, serveUDP(t, func(req []byte) [][]byte {
		b := fakeBedrock("MCPE;Dedicated Server;766;1.21.50;7;30;")(req)
		if b == nil {
			return nil
		}
		return [][]byte{b[0][:len(b[0])-5]}
	})), ReasonProtocol)
	quick := m
	quick.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "silent", runService(t, p, quick, serveUDP(t, func([]byte) [][]byte { return nil })), ReasonTimeout)
	wantReason(t, "closed", runService(t, p, m, ports.RefusingUDP(t)), closedUDPReason())
}

func TestGameQuake3(t *testing.T) {
	p := &Prober{}
	m := Module{Prober: "game", Game: GameModule{Protocol: "quake3"}}
	if m.check() != nil || m.Protocol() != 7 {
		t.Fatalf("a quake3 module is of protocol 7: %d", m.Protocol())
	}
	r := runService(t, p, m, serveUDP(t, fakeQuake3(`\sv_hostname\Frag Fest\mapname\q3dm17\sv_maxclients\16\g_gametype\0`,
		`12 48 "Doom"`, `3 120 "Sarge"`, `0 999 "^1Visor"`)))
	wantReason(t, "quake3", r, "")
	if n, _ := sampleValue(r, "probe_game_players"); n != 3 {
		t.Errorf("players: %v", r.Samples)
	}
	if n, _ := sampleValue(r, "probe_game_max_players"); n != 16 {
		t.Errorf("max players: %v", r.Samples)
	}
	r = runService(t, p, m, serveUDP(t, fakeQuake3(`\sv_maxClients\24\mapname\mp_crash`)))
	if n, _ := sampleValue(r, "probe_game_max_players"); !r.Success || n != 24 {
		t.Errorf("an empty server, its setting's name in another case: %+v", r)
	}
	wantReason(t, "no settings", runService(t, p, m, serveUDP(t, func(req []byte) [][]byte {
		return [][]byte{append(bytes.Clone(q3Prefix), "statusResponse\nhello\n"...)}
	})), ReasonProtocol)
	quick := m
	quick.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "another answer", runService(t, p, quick, serveUDP(t, func(req []byte) [][]byte {
		return [][]byte{append(bytes.Clone(q3Prefix), "print\nbanned\n"...)}
	})), ReasonTimeout)
	wantReason(t, "closed", runService(t, p, m, ports.RefusingUDP(t)), closedUDPReason())
}

func TestGameFiveM(t *testing.T) {
	players := `[{"endpoint":"127.0.0.1","id":1,"identifiers":["license:abc"],"name":"Niko","ping":40},{"id":2,"name":"Roman","ping":51}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/info.json":
			_, _ = io.WriteString(w, `{"enhancedHostSupport":true,"resources":["mapmanager","chat"],"server":"FXServer-master SERVER v1.0.0.7290 linux",
				"vars":{"sv_maxClients":"48","sv_projectName":"Example RP","gamename":"gta5"},"version":1234567}`)
		case "/players.json":
			_, _ = io.WriteString(w, players)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p := &Prober{}
	m := Module{Prober: "game", Game: GameModule{Protocol: "fivem"}}
	if m.check() != nil || m.Protocol() != 7 {
		t.Fatalf("a fivem module is of protocol 7: %d", m.Protocol())
	}
	addr := strings.TrimPrefix(srv.URL, "http://")
	r := runService(t, p, m, addr)
	wantReason(t, "fivem", r, "")
	if n, _ := sampleValue(r, "probe_game_players"); n != 2 {
		t.Errorf("players: %v", r.Samples)
	}
	if n, _ := sampleValue(r, "probe_game_max_players"); n != 48 {
		t.Errorf("max players: %v", r.Samples)
	}
	players = `{"error": "the players are private"}`
	r = runService(t, p, m, addr)
	if _, ok := sampleValue(r, "probe_game_players"); !r.Success || ok {
		t.Errorf("a server that keeps its players to itself is up, without them: %+v", r)
	}

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info.json" && r.URL.RawQuery == "" {
			_, _ = io.WriteString(w, `<html>not a game server</html>`)
			return
		}
		http.Error(w, "no", http.StatusNotFound)
	}))
	t.Cleanup(other.Close)
	wantReason(t, "a web server", runService(t, p, m, strings.TrimPrefix(other.URL, "http://")), ReasonProtocol)
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)
	wantReason(t, "no info.json", runService(t, p, m, strings.TrimPrefix(missing.URL, "http://")), ReasonHTTPStatus)
	wantReason(t, "closed", runService(t, p, m, ports.Refusing(t)), ReasonConnect)

	// a game protocol an older probe does not know is of the seventh protocol; the first two are not
	for proto, want := range map[string]int{"minecraft": 5, "source": 5, "bedrock": 7, "quake3": 7, "fivem": 7} {
		if got := (&Module{Prober: "game", Game: GameModule{Protocol: proto}}).Protocol(); got != want {
			t.Errorf("%s is of protocol %d, not %d", proto, got, want)
		}
	}
}
