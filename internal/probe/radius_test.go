package probe

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// fakeRADIUS is a RADIUS server that knows the client by secret and the user probe by password: it
// checks the request's Message-Authenticator (dropping the request when it does not check, as servers
// do), recovers the password, and answers with code (Access-Accept when the password is right and code
// is 0, Access-Reject when it is wrong), signing the answer with its secret and a Message-Authenticator.
func fakeRADIUS(t *testing.T, serverSecret, password string, answer byte) string {
	t.Helper()
	return serveUDP(t, func(req []byte) [][]byte {
		secret, code := serverSecret, answer
		if len(req) < radiusHeader || req[0] != radiusAccessRequest {
			return nil
		}
		auth := req[4:radiusHeader]
		attrs := map[byte][]byte{}
		var macAt int
		for i := radiusHeader; i+2 <= len(req); i += int(req[i+1]) {
			if req[i+1] < 2 {
				return nil
			}
			attrs[req[i]] = req[i+2 : i+int(req[i+1])]
			if req[i] == radiusMessageAuth {
				macAt = i + 2
			}
		}
		if code == 0xff { // a server that checks nothing and answers with the wrong secret
			code = radiusAccessAccept
			secret += "-other"
		} else {
			c := bytes.Clone(req)
			clear(c[macAt : macAt+16])
			mac := hmac.New(md5.New, []byte(secret))
			mac.Write(c)
			if macAt == 0 || !hmac.Equal(mac.Sum(nil), attrs[radiusMessageAuth]) {
				return nil // dropped, as a server drops a request it cannot trust
			}
		}
		got := radiusUnhide(attrs[radiusUserPassword], []byte(secret), auth)
		if code == 0 {
			code = radiusAccessAccept
			called, hasCalled := attrs[radiusCalledStation]
			if string(attrs[radiusUserName]) != "probe" || got != password || string(attrs[radiusNASIdentifier]) == "" ||
				hasCalled && string(called) != "AA-BB-CC-DD-EE-FF:corp" {
				code = radiusAccessReject
			}
		}
		// the answer: the Message-Authenticator over the answer with the request's authenticator, then
		// the Response Authenticator over it all
		out := []byte{code, req[1], 0, 0}
		out = append(out, auth...)
		out = append(out, radiusMessageAuth, 18)
		out = append(out, make([]byte, 16)...)
		if code == radiusAccessReject {
			out = append(out, radiusReplyMessage, byte(2+len("Bad password")))
			out = append(out, "Bad password"...)
		}
		binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
		mac := hmac.New(md5.New, []byte(secret))
		mac.Write(out)
		copy(out[radiusHeader+2:], mac.Sum(nil))
		h := md5.New()
		h.Write(out)
		h.Write([]byte(secret))
		copy(out[4:radiusHeader], h.Sum(nil))
		return [][]byte{out}
	})
}

// radiusUnhide recovers a hidden User-Password, as a server does.
func radiusUnhide(c, secret, auth []byte) string {
	out := make([]byte, len(c))
	prev := auth
	for i := 0; i+16 <= len(c); i += 16 {
		h := md5.New()
		h.Write(secret)
		h.Write(prev)
		sum := h.Sum(nil)
		for j := range 16 {
			out[i+j] = c[i+j] ^ sum[j]
		}
		prev = c[i : i+16]
	}
	return string(bytes.TrimRight(out, "\x00"))
}

func TestRADIUS(t *testing.T) {
	dir := t.TempDir()
	for name, v := range map[string]string{"pw": "correct horse battery staple, longer than sixteen", "secret": "testing123", "other": "nope"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &Prober{SecretsDir: dir}
	server := fakeRADIUS(t, "testing123", "correct horse battery staple, longer than sixteen", 0)
	mod := func(password, secret string) Module {
		return Module{Prober: "radius", RADIUS: RADIUSModule{Username: "probe", PasswordFile: password, SecretFile: secret}}
	}
	wantReason(t, "accept", runService(t, p, mod("pw", "secret"), server), "")
	r := runService(t, p, mod("other", "secret"), server)
	wantReason(t, "reject", r, ReasonAuth)
	if !strings.Contains(r.Detail, "Access-Reject") || !strings.Contains(r.Detail, "Bad password") || strings.Contains(r.Detail, "nope") {
		t.Errorf("the reject's detail: %q", r.Detail)
	}
	nas := mod("pw", "secret")
	nas.RADIUS.NASIdentifier = "edge-a"
	wantReason(t, "nas identifier", runService(t, p, nas, server), "")
	stations := mod("pw", "secret")
	stations.RADIUS.CalledStationID, stations.RADIUS.CallingStationID = "AA-BB-CC-DD-EE-FF:corp", "11-22-33-44-55-66"
	wantReason(t, "station ids", runService(t, p, stations, server), "")
	stations.RADIUS.CalledStationID = "AA-BB-CC-DD-EE-FF:guest"
	wantReason(t, "another station", runService(t, p, stations, server), ReasonAuth)

	// a wrong secret: a server that checks the Message-Authenticator drops the request; one that does
	// not answers with an authenticator that does not check
	short := mod("pw", "other")
	short.Timeout = Duration(1500 * time.Millisecond)
	wantReason(t, "wrong secret, dropped", runService(t, p, short, server), ReasonTimeout)
	careless := fakeRADIUS(t, "testing123", "", 0xff)
	r = runService(t, p, mod("pw", "secret"), careless)
	wantReason(t, "wrong secret, answered", r, ReasonAuth)
	if strings.Contains(r.Detail, "testing123") {
		t.Errorf("the secret in the detail: %q", r.Detail)
	}
	wantReason(t, "challenge", runService(t, p, mod("pw", "secret"), fakeRADIUS(t, "testing123", "", radiusAccessChallenge)), ReasonBanner)
	wantReason(t, "accounting", runService(t, p, mod("pw", "secret"), fakeRADIUS(t, "testing123", "", 5)), ReasonProtocol)

	silent := serveUDP(t, func([]byte) [][]byte { return nil })
	quick := mod("pw", "secret")
	quick.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "silent", runService(t, p, quick, silent), ReasonTimeout)
	wantReason(t, "closed", runService(t, p, mod("pw", "secret"), ports.RefusingUDP(t)), closedUDPReason())
	// an answer to another request, and a short one, are passed over
	stray := serveUDP(t, func(req []byte) [][]byte { return [][]byte{{2, req[1] + 1, 0, 20}, {2}} })
	wantReason(t, "stray", runService(t, p, quick, stray), ReasonTimeout)
	wantReason(t, "no secret file", runService(t, p, mod("pw", "missing"), server), ReasonConfig)

	// the password hidden as RFC 2865's example (section 7.1) has it
	auth, _ := hex.DecodeString("0f403f9473978057bd83d5cb98f4227a")
	if h := hex.EncodeToString(radiusHide([]byte("arctangent"), []byte("xyzzy5461"), auth)); h != "0dbe708d93d413ce3196e43f782a0aee" {
		t.Errorf("radiusHide: %s", h)
	}
	long := strings.Repeat("0123456789", 5)
	if got := radiusUnhide(radiusHide([]byte(long), []byte("s"), auth), []byte("s"), auth); got != long {
		t.Errorf("a password of several blocks: %q", got)
	}
	for want, m := range map[string]Module{
		"a username and the shared":   {Prober: "radius", RADIUS: RADIUSModule{SecretFile: "secret"}},
		"radius.username":             {Prober: "radius", RADIUS: RADIUSModule{Username: "a\nb", SecretFile: "secret"}},
		"radius.nas_identifier":       {Prober: "radius", RADIUS: RADIUSModule{Username: "u", SecretFile: "s", NASIdentifier: strings.Repeat("n", 300)}},
		"radius.calling_station_id":   {Prober: "radius", RADIUS: RADIUSModule{Username: "u", SecretFile: "s", CallingStationID: "a\tb"}},
		"radius.secret_file":          {Prober: "radius", RADIUS: RADIUSModule{Username: "u", SecretFile: "/etc/raddb/clients.conf"}},
		"radius.password_file \"../p": {Prober: "radius", RADIUS: RADIUSModule{Username: "u", SecretFile: "s", PasswordFile: "../pw"}},
	} {
		err := m.check()
		if err == nil {
			err = CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
