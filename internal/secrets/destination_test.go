package secrets

import "testing"

// TestSameDestination: a path, a query or the way an address is written leaves it the same destination; the
// host, the port and TLS turned off make it another.
func TestSameDestination(t *testing.T) {
	for _, c := range []struct {
		was, now string
		same     bool
	}{
		{"https://hooks.example.com/a", "https://hooks.example.com/b?c=d", true},
		{"https://hooks.example.com", "https://HOOKS.example.com:443/", true},
		{"http://127.0.0.1:8428", "http://127.0.0.1:8428/insert/0", true},
		{"http://hooks.example.com:8443/a", "https://hooks.example.com:8443/a", true}, // TLS turned on
		{"https://hooks.example.com", "", true},                                       // goes nowhere
		{"", "", true},
		{"not an address", "not an address", true},
		{"https://hooks.example.com/a", "https://hooks.example.net/a", false},
		{"https://hooks.example.com/a", "https://hooks.example.com.example.net/a", false},
		{"https://hooks.example.com/a", "https://hooks.example.com@example.net/a", false},
		{"https://hooks.example.com/a", "https://hooks.example.com:8443/a", false},
		{"https://hooks.example.com:8443/a", "http://hooks.example.com:8443/a", false}, // TLS turned off
		{"http://hooks.example.com/a", "https://hooks.example.com/a", false},           // port 443, not 80
		{"", "https://hooks.example.com/a", false},                                     // it went nowhere
		{"https://hooks.example.com/a", "hooks.example.com/a", false},
		{"https://hooks.example.com/a", "https://hooks.example.com/%zz", false},
	} {
		if got := SameDestination(c.was, c.now); got != c.same {
			t.Errorf("%q to %q: %v", c.was, c.now, got)
		}
	}
}

// TestSameMailServer: the server, its port and TLS turned off make it another destination.
func TestSameMailServer(t *testing.T) {
	was := MailServer{"smtp.example.com", "587", "starttls"}
	for now, same := range map[MailServer]bool{
		was: true, {"SMTP.example.com", "587", "tls"}: true, {"", "587", "none"}: true,
		{"smtp.example.net", "587", "starttls"}: false, {"smtp.example.com", "25", "starttls"}: false, {"smtp.example.com", "587", "none"}: false,
	} {
		if got := was.Same(now); got != same {
			t.Errorf("%v: %v", now, got)
		}
	}
	plain := MailServer{"relay.example.com", "25", "none"}
	if !plain.Same(plain) || !plain.Same(MailServer{"relay.example.com", "25", "starttls"}) || (MailServer{}).Same(plain) {
		t.Error("a relay without TLS")
	}
}

// TestServerOf: a server has one name however its address is written, and what the path, the query or the user's part
// may hold is not in it.
func TestServerOf(t *testing.T) {
	for address, want := range map[string]string{
		"https://hooks.example.com/services/a-secret?key=another": "https://hooks.example.com",
		"https://HOOKS.example.com:443":                           "https://hooks.example.com",
		"https://hooks.example.com:80/a":                          "https://hooks.example.com:80",
		"http://hooks.example.com:80/a":                           "http://hooks.example.com",
		"https://name:a-secret@hooks.example.com:8443/a":          "https://hooks.example.com:8443",
		"http://[2001:db8::1]/a":                                  "http://[2001:db8::1]",
		"http://[2001:db8::1]:8080/a":                             "http://[2001:db8::1]:8080",
		"smtp.example.com:587":                                    "",
		"ftp://files.example.com":                                 "",
		"":                                                        "",
	} {
		if got := ServerOf(address); got != want {
			t.Errorf("%q is %q, not %q", address, got, want)
		}
	}
}
