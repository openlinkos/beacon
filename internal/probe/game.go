package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
)

// ---- game

// Game servers, in the query protocols most servers answer:
//
//   - minecraft, Minecraft Java edition's server list ping (the status a client shows in its server
//     list): over TCP, a handshake asking for the status state, then a status request; the answer is
//     JSON with the version, the players online and the most the server takes. A target without a
//     port is looked up as the game does, by its _minecraft._tcp SRV record, and 25565 without one.
//   - source, the Source engine's A2S_INFO query (Counter-Strike, Team Fortress 2, Garry's Mod, Rust,
//     ARK and the many servers that speak it): over UDP (27015 when the target names no port); a
//     server that answers with a challenge is asked again with it, as the protocol has done since 2020.
//   - bedrock (protocol 7), Minecraft Bedrock edition's server list: RakNet's unconnected ping over UDP
//     (19132), answered by an unconnected pong whose server id holds the players.
//   - quake3 (protocol 7), id Tech 3's getstatus (Quake III Arena, OpenArena, Urban Terror,
//     Wolfenstein: Enemy Territory, Call of Duty 1 to 4, Jedi Academy and others): over UDP (27960); the
//     answer lists the server's settings, sv_maxclients among them, and a line for each player.
//   - fivem (protocol 7), a FiveM or RedM server's own HTTP endpoints on its game port (TCP 30120):
//     /info.json for its settings (sv_maxClients), /players.json for the players.
//
// Up when the server answers with its status; the players are results (probe_game_players and
// probe_game_max_players), left out when the server does not say. Failures: dns, connect and timeout
// as for any connection (a server on UDP that is down shows as a timeout, or as connect when its port
// is closed); protocol when what answers does not speak the game's protocol; http_status when a FiveM
// server's /info.json answers otherwise than 200.

func (g *GameModule) check() error {
	if g.Protocol != "" && !slices.Contains(GameProtocols, g.Protocol) {
		return fmt.Errorf("game.protocol must be one of %s, not %q", strings.Join(GameProtocols, ", "), g.Protocol)
	}
	return nil
}

// gameStatus is what a game server says of itself. noPlayers: it did not say how many play.
type gameStatus struct {
	players, maxPlayers int
	noPlayers           bool
}

func (p *Prober) game(ctx context.Context, m GameModule, target string) Result {
	var st gameStatus
	var err error
	switch m.Protocol {
	case "minecraft":
		st, err = p.minecraft(ctx, m.IPConfig, target)
	case "source":
		st, err = p.source(ctx, m.IPConfig, target)
	case "bedrock":
		st, err = p.bedrock(ctx, m.IPConfig, target)
	case "quake3":
		st, err = p.quake3(ctx, m.IPConfig, target)
	case "fivem":
		st, err = p.fivem(ctx, m.IPConfig, target)
	default:
		err = configError("game.protocol %q", m.Protocol)
	}
	if err != nil {
		return failed(ctx, Result{}, err)
	}
	if st.noPlayers {
		return Result{Success: true}
	}
	return Result{Success: true, Samples: []Sample{
		{Name: "probe_game_players", Value: float64(st.players)},
		{Name: "probe_game_max_players", Value: float64(st.maxPlayers)},
	}}
}

// ---- minecraft: the server list ping (https://minecraft.wiki/w/Java_Edition_protocol/Server_List_Ping)

// minecraftAddr is where a Minecraft server is: the target when it names a port; otherwise its SRV
// record's host and port, or the target on 25565.
func (p *Prober) minecraftAddr(ctx context.Context, target string) string {
	if _, _, err := net.SplitHostPort(target); err == nil {
		return target
	}
	host := strings.Trim(target, "[]")
	if net.ParseIP(host) == nil {
		res := p.Resolver
		if res == nil {
			res = net.DefaultResolver
		}
		if _, srvs, err := res.LookupSRV(ctx, "minecraft", "tcp", host); err == nil && len(srvs) > 0 && srvs[0].Target != "." {
			return net.JoinHostPort(strings.TrimSuffix(srvs[0].Target, "."), strconv.Itoa(int(srvs[0].Port)))
		}
	}
	return net.JoinHostPort(host, "25565")
}

func (p *Prober) minecraft(ctx context.Context, ip IPConfig, target string) (gameStatus, error) {
	addr := p.minecraftAddr(ctx, target)
	conn, err := p.connect(ctx, ip, addr, ServiceTLS{}, &Result{})
	if err != nil {
		return gameStatus{}, err
	}
	defer func() { _ = conn.Close() }()
	host, portText, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portText)
	// the handshake: protocol version -1 (any: the server answers with its own), the address as the
	// player typed it, the port, and the status state (1)
	hs := mcVarint(nil, 0)
	hs = mcVarint(hs, -1)
	hs = mcString(hs, host)
	hs = binary.BigEndian.AppendUint16(hs, uint16(port))
	hs = mcVarint(hs, 1)
	out := mcPacket(nil, hs)
	out = mcPacket(out, mcVarint(nil, 0)) // the status request
	if _, err := conn.Write(out); err != nil {
		return gameStatus{}, err
	}
	rd := bufio.NewReader(conn)
	n, err := mcReadVarint(rd)
	if err != nil {
		return gameStatus{}, mcError(err)
	}
	if n < 2 || n > maxServiceMessage {
		return gameStatus{}, protocolError("a Minecraft packet of %d bytes", n)
	}
	// the packet's id first, so that what is not Minecraft (an HTTP answer, say) fails at once
	id, err := mcReadVarint(rd)
	switch {
	case err != nil:
		return gameStatus{}, mcError(err)
	case id != 0:
		return gameStatus{}, protocolError("not a Minecraft status answer (packet %d)", id)
	}
	size, err := mcReadVarint(rd)
	switch {
	case err != nil:
		return gameStatus{}, mcError(err)
	case size < 0 || size > n-2:
		return gameStatus{}, protocolError("a Minecraft status answer with a malformed string")
	}
	text := make([]byte, size)
	if _, err := io.ReadFull(rd, text); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return gameStatus{}, protocolError("a Minecraft packet cut short")
		}
		return gameStatus{}, err
	}
	var status struct {
		Version *struct {
			Name string `json:"name"`
		} `json:"version"`
		Players *struct {
			Max    int `json:"max"`
			Online int `json:"online"`
		} `json:"players"`
	}
	if err := json.Unmarshal(text, &status); err != nil || status.Version == nil {
		return gameStatus{}, protocolError("the Minecraft status is not the JSON a server sends")
	}
	st := gameStatus{}
	if status.Players != nil { // a server may hide its players
		st.players, st.maxPlayers = status.Players.Online, status.Players.Max
	}
	return st, nil
}

// mcError is protocol for an answer that is not a Minecraft packet, the error itself otherwise.
func mcError(err error) error {
	if errors.Is(err, errVarint) {
		return protocolError("not a Minecraft packet")
	}
	return err
}

var errVarint = errors.New("a VarInt longer than 5 bytes")

// mcVarint appends v as a VarInt: seven bits a byte, the lowest first, the top bit set on all but the
// last, a negative number as its 32-bit two's complement.
func mcVarint(b []byte, v int32) []byte {
	u := uint32(v)
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}

func mcReadVarint(r io.ByteReader) (int, error) {
	var u uint32
	for i := range 5 {
		c, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		u |= uint32(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return int(int32(u)), nil
		}
	}
	return 0, errVarint
}

func mcString(b []byte, s string) []byte {
	return append(mcVarint(b, int32(len(s))), s...)
}

// mcPacket appends a packet: its length, then the packet (its id and fields).
func mcPacket(b, pkt []byte) []byte {
	return append(mcVarint(b, int32(len(pkt))), pkt...)
}

// ---- source: A2S_INFO (https://developer.valvesoftware.com/wiki/Server_queries)

var (
	a2sPrefix  = []byte{0xff, 0xff, 0xff, 0xff}
	a2sRequest = append(append(slices.Clone(a2sPrefix), 'T'), "Source Engine Query\x00"...)
)

const (
	a2sInfo      = 'I'
	a2sChallenge = 'A'
)

func (p *Prober) source(ctx context.Context, ip IPConfig, target string) (gameStatus, error) {
	conn, err := p.dialUDP(ctx, ip, withPort(target, "27015"))
	if err != nil {
		return gameStatus{}, err
	}
	defer func() { _ = conn.Close() }()
	answer := func(b []byte) bool {
		return len(b) >= 5 && bytes.Equal(b[:4], a2sPrefix) && (b[4] == a2sInfo || b[4] == a2sChallenge)
	}
	req := a2sRequest
	for range 3 {
		b, err := exchangeUDP(ctx, conn, req, answer)
		if err != nil {
			return gameStatus{}, err
		}
		if b[4] == a2sInfo {
			return parseA2SInfo(b[5:])
		}
		if len(b) < 9 {
			return gameStatus{}, protocolError("an A2S challenge without its number")
		}
		req = append(slices.Clone(a2sRequest), b[5:9]...)
	}
	return gameStatus{}, protocolError("the server answered every request with a new challenge")
}

// parseA2SInfo reads an A2S_INFO answer after its header: the protocol, the server's name, map,
// folder and game, the Steam application id, then the players and the most it takes.
func parseA2SInfo(b []byte) (gameStatus, error) {
	bad := protocolError("a malformed A2S_INFO answer")
	if len(b) < 1 {
		return gameStatus{}, bad
	}
	b = b[1:]
	for range 4 {
		i := bytes.IndexByte(b, 0)
		if i < 0 {
			return gameStatus{}, bad
		}
		b = b[i+1:]
	}
	if len(b) < 4 {
		return gameStatus{}, bad
	}
	return gameStatus{players: int(b[2]), maxPlayers: int(b[3])}, nil
}
