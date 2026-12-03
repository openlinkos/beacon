package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// fakeMinecraft answers the server list ping with status, after checking the handshake asks for it.
func fakeMinecraft(status string) func(net.Conn) {
	return func(c net.Conn) {
		rd := bufio.NewReader(c)
		read := func() []byte {
			n, err := mcReadVarint(rd)
			if err != nil || n > 1024 {
				return nil
			}
			b := make([]byte, n)
			if _, err := io.ReadFull(rd, b); err != nil {
				return nil
			}
			return b
		}
		hs := read()
		if len(hs) < 4 || hs[0] != 0 || hs[len(hs)-1] != 1 { // packet 0, next state status
			return
		}
		if req := read(); !bytes.Equal(req, []byte{0}) {
			return
		}
		_, _ = c.Write(mcPacket(nil, mcString(mcVarint(nil, 0), status)))
	}
}

// fakeA2S answers A2S_INFO as a Source server does: with a challenge first when challenge is set.
func fakeA2S(challenge bool, players, maxPlayers byte) func([]byte) [][]byte {
	number := []byte{1, 2, 3, 4}
	return func(req []byte) [][]byte {
		if !bytes.HasPrefix(req, a2sRequest) {
			return nil
		}
		if challenge && !bytes.Equal(req[len(a2sRequest):], number) {
			return [][]byte{append(append(bytes.Clone(a2sPrefix), a2sChallenge), number...)}
		}
		info := append(bytes.Clone(a2sPrefix), a2sInfo, 17)
		for _, s := range []string{"A server", "de_dust2", "csgo", "Counter-Strike"} {
			info = append(append(info, s...), 0)
		}
		info = binary.LittleEndian.AppendUint16(info, 730)
		info = append(info, players, maxPlayers, 0, 'd', 'l', 0, 1)
		return [][]byte{info}
	}
}

func sampleValue(r Result, name string) (float64, bool) {
	for _, s := range r.Samples {
		if s.Name == name {
			return s.Value, true
		}
	}
	return 0, false
}

func TestGameMinecraft(t *testing.T) {
	p := &Prober{}
	mc := Module{Prober: "game", Game: GameModule{Protocol: "minecraft"}}
	up := serveFake(t, fakeMinecraft(`{"version":{"name":"1.21.4","protocol":769},"players":{"max":20,"online":3,"sample":[]},"description":{"text":"A Minecraft Server"}}`))
	r := runService(t, p, mc, up)
	wantReason(t, "minecraft", r, "")
	if n, _ := sampleValue(r, "probe_game_players"); n != 3 {
		t.Errorf("players: %v", r.Samples)
	}
	if n, _ := sampleValue(r, "probe_game_max_players"); n != 20 {
		t.Errorf("max players: %v", r.Samples)
	}
	hidden := serveFake(t, fakeMinecraft(`{"version":{"name":"Paper 1.21","protocol":767},"description":"hidden"}`))
	wantReason(t, "players hidden", runService(t, p, mc, hidden), "")
	wantReason(t, "not a status", runService(t, p, mc, serveFake(t, fakeMinecraft(`{"error":"nope"}`))), ReasonProtocol)
	httpish := serveFake(t, func(c net.Conn) {
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		_, _ = io.Copy(io.Discard, c)
	})
	wantReason(t, "http", runService(t, p, mc, httpish), ReasonProtocol)
	silent := serveFake(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	quick := mc
	quick.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "silent", runService(t, p, quick, silent), ReasonTimeout)
	closed := func() string {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_ = ln.Close()
		return ln.Addr().String()
	}()
	wantReason(t, "closed", runService(t, p, mc, closed), ReasonConnect)

	// VarInts as the protocol's own examples have them
	for v, want := range map[int32][]byte{0: {0}, 1: {1}, 127: {0x7f}, 128: {0x80, 1}, 25565: {0xdd, 0xc7, 1}, -1: {0xff, 0xff, 0xff, 0xff, 0x0f}} {
		got := mcVarint(nil, v)
		back, err := mcReadVarint(bytes.NewReader(got))
		if !bytes.Equal(got, want) || err != nil || back != int(v) {
			t.Errorf("varint %d: % x, back %d %v", v, got, back, err)
		}
	}
	if _, err := mcReadVarint(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 1})); err == nil {
		t.Error("a VarInt of six bytes")
	}

	// without a port: the SRV record, then 25565
	if got := p.minecraftAddr(context.Background(), "192.0.2.1"); got != "192.0.2.1:25565" {
		t.Errorf("an address without a port: %s", got)
	}
	if got := p.minecraftAddr(context.Background(), "mc.example.com:25570"); got != "mc.example.com:25570" {
		t.Errorf("with a port: %s", got)
	}
}

func TestGameSource(t *testing.T) {
	p := &Prober{}
	src := Module{Prober: "game", Game: GameModule{Protocol: "source"}}
	r := runService(t, p, src, serveUDP(t, fakeA2S(false, 12, 24)))
	wantReason(t, "source", r, "")
	if n, _ := sampleValue(r, "probe_game_players"); n != 12 {
		t.Errorf("players: %v", r.Samples)
	}
	r = runService(t, p, src, serveUDP(t, fakeA2S(true, 5, 32)))
	wantReason(t, "challenge", r, "")
	if n, _ := sampleValue(r, "probe_game_max_players"); n != 32 {
		t.Errorf("max players: %v", r.Samples)
	}
	wantReason(t, "closed", runService(t, p, src, closedUDP(t)), closedUDPReason())
	quick := src
	quick.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "silent", runService(t, p, quick, serveUDP(t, func([]byte) [][]byte { return nil })), ReasonTimeout)
	wantReason(t, "malformed", runService(t, p, src, serveUDP(t, func([]byte) [][]byte {
		return [][]byte{append(bytes.Clone(a2sPrefix), a2sInfo, 17, 'x')}
	})), ReasonProtocol)
	wantReason(t, "endless challenges", runService(t, p, src, serveUDP(t, func([]byte) [][]byte {
		return [][]byte{append(bytes.Clone(a2sPrefix), a2sChallenge, 9, 9, 9, 9)}
	})), ReasonProtocol)

	for want, m := range map[string]Module{
		"game.protocol must be": {Prober: "game", Game: GameModule{Protocol: "quake"}},
		"game: the protocol":    {Prober: "game"},
	} {
		if err := m.check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
