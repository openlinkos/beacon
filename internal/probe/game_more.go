package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The game query protocols of the seventh probe protocol: Minecraft Bedrock, id Tech 3 and FiveM.

// ---- bedrock: RakNet's unconnected ping (https://minecraft.wiki/w/RakNet#Unconnected_Ping)

// raknetMagic is the "offline message" id RakNet puts in every message outside a connection.
var raknetMagic = []byte{0x00, 0xff, 0xff, 0x00, 0xfe, 0xfe, 0xfe, 0xfe, 0xfd, 0xfd, 0xfd, 0xfd, 0x12, 0x34, 0x56, 0x78}

const (
	raknetUnconnectedPing = 0x01
	raknetUnconnectedPong = 0x1c
	raknetPongHeader      = 1 + 8 + 8 + 16 + 2 // id, the ping's time, the server's GUID, the magic, the id's length
)

func (p *Prober) bedrock(ctx context.Context, ip IPConfig, target string) (gameStatus, error) {
	conn, err := p.dialUDP(ctx, ip, withPort(target, "19132"))
	if err != nil {
		return gameStatus{}, err
	}
	defer func() { _ = conn.Close() }()
	now := time.Now()
	ping := make([]byte, 0, 1+8+16+8)
	ping = append(ping, raknetUnconnectedPing)
	ping = binary.BigEndian.AppendUint64(ping, uint64(now.UnixMilli()))
	ping = append(ping, raknetMagic...)
	ping = binary.BigEndian.AppendUint64(ping, uint64(now.UnixNano()))
	b, err := exchangeUDP(ctx, conn, ping, func(b []byte) bool {
		return len(b) >= raknetPongHeader && b[0] == raknetUnconnectedPong && bytes.Equal(b[17:33], raknetMagic)
	})
	if err != nil {
		return gameStatus{}, err
	}
	return parseBedrockPong(b)
}

// parseBedrockPong reads an unconnected pong's server id: MCPE (or MCEE, Education edition), the MOTD,
// the protocol, the version, the players online, the most it takes and more, separated by semicolons.
func parseBedrockPong(b []byte) (gameStatus, error) {
	n := int(binary.BigEndian.Uint16(b[33:35]))
	if raknetPongHeader+n > len(b) {
		return gameStatus{}, protocolError("an unconnected pong cut short")
	}
	fields := strings.Split(string(b[raknetPongHeader:raknetPongHeader+n]), ";")
	if len(fields) < 6 || fields[0] != "MCPE" && fields[0] != "MCEE" {
		return gameStatus{}, protocolError("not a Minecraft Bedrock server's id")
	}
	online, err1 := strconv.Atoi(fields[4])
	most, err2 := strconv.Atoi(fields[5])
	if err1 != nil || err2 != nil || online < 0 || most < 0 {
		return gameStatus{}, protocolError("a Minecraft Bedrock server's id without its players")
	}
	return gameStatus{players: online, maxPlayers: most}, nil
}

// ---- quake3: id Tech 3's getstatus (https://www.ioquake3.org)

var (
	q3Prefix   = []byte{0xff, 0xff, 0xff, 0xff}
	q3Request  = append(append([]byte{}, q3Prefix...), "getstatus\n"...)
	q3Response = []byte("statusResponse")
)

func (p *Prober) quake3(ctx context.Context, ip IPConfig, target string) (gameStatus, error) {
	conn, err := p.dialUDP(ctx, ip, withPort(target, "27960"))
	if err != nil {
		return gameStatus{}, err
	}
	defer func() { _ = conn.Close() }()
	b, err := exchangeUDP(ctx, conn, q3Request, func(b []byte) bool {
		return bytes.HasPrefix(b, q3Prefix) && bytes.HasPrefix(b[len(q3Prefix):], q3Response)
	})
	if err != nil {
		return gameStatus{}, err
	}
	return parseQuake3Status(b[len(q3Prefix)+len(q3Response):])
}

// parseQuake3Status reads a statusResponse after its name: a line break, the server's settings as
// \key\value pairs on one line, then a line for each player (score, ping and name).
func parseQuake3Status(b []byte) (gameStatus, error) {
	lines := strings.Split(strings.TrimLeft(string(b), "\r\n"), "\n")
	info := strings.TrimSpace(lines[0])
	if !strings.HasPrefix(info, `\`) {
		return gameStatus{}, protocolError("a statusResponse without the server's settings")
	}
	var st gameStatus
	kv := strings.Split(info[1:], `\`)
	for i := 0; i+1 < len(kv); i += 2 {
		if strings.EqualFold(kv[i], "sv_maxclients") {
			st.maxPlayers, _ = strconv.Atoi(strings.TrimSpace(kv[i+1]))
		}
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) != "" {
			st.players++
		}
	}
	return st, nil
}

// ---- fivem: a FiveM or RedM server's HTTP endpoints on its game port

const (
	maxFiveMInfo    = 2 << 20 // its settings, with its resources and icon
	maxFiveMPlayers = 4 << 20 // a player each, with their identifiers
)

func (p *Prober) fivem(ctx context.Context, ip IPConfig, target string) (gameStatus, error) {
	base := "http://" + withPort(target, "30120")
	c := p.client(ip, false)
	body, err := p.fivemGet(ctx, c, base+"/info.json", maxFiveMInfo)
	if err != nil {
		return gameStatus{}, err
	}
	var info struct {
		Vars map[string]any `json:"vars"`
	}
	if err := json.Unmarshal(body, &info); err != nil || info.Vars == nil {
		return gameStatus{}, protocolError("not a FiveM server's info.json")
	}
	st := gameStatus{}
	switch v := info.Vars["sv_maxClients"].(type) {
	case string:
		st.maxPlayers, _ = strconv.Atoi(strings.TrimSpace(v))
	case float64:
		st.maxPlayers = int(v)
	}
	body, err = p.fivemGet(ctx, c, base+"/players.json", maxFiveMPlayers)
	if err != nil && ctx.Err() != nil {
		return gameStatus{}, err
	}
	var players []json.RawMessage
	if err == nil && json.Unmarshal(body, &players) == nil {
		st.players = len(players)
		return st, nil
	}
	return gameStatus{noPlayers: true}, nil // up, though it keeps its players to itself
}

// fivemGet reads one of a FiveM server's endpoints, at most limit bytes.
func (p *Prober) fivemGet(ctx context.Context, c *http.Client, url string, limit int64) ([]byte, error) {
	req, err := p.request(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, configError("%v", err)
	}
	resp, err := c.Do(req) //nolint:bodyclose // drain closes the body
	if err != nil {
		return nil, err
	}
	body := drain(resp.Body, limit+1)
	switch {
	case resp.StatusCode != http.StatusOK:
		return nil, &stepError{ReasonHTTPStatus, fmt.Errorf("%s answered %s", url, resp.Status)}
	case int64(len(body)) > limit:
		return nil, protocolError("%s answered with more than %d bytes", url, limit)
	}
	return body, nil
}
