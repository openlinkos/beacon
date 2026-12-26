package config

import "testing"

func TestPrivateURL(t *testing.T) {
	for address, private := range map[string]bool{
		"":                               true,
		"http://localhost:17001":         true,
		"http://beacon.localhost":        true,
		"http://127.0.0.1:17001":         true,
		"http://[::1]:17001":             true,
		"http://192.168.1.5:17001":       true,
		"http://10.0.0.2":                true,
		"http://100.100.1.2":             true,
		"http://[fd00::1]":               true,
		"http://[fe80::1]":               true,
		"http://beacon:17001":            true,
		"https://beacon.internal":        true,
		"https://beacon.lan":             true,
		"https://beacon.home.arpa.":      true,
		"https://beacon.example.com":     false,
		"https://BEACON.example.com./":   false,
		"http://203.0.113.7:17001":       false,
		"http://[2001:db8::7]:17001":     false,
		"https://internal.example.com":   false,
		"https://localhost.example.com/": false,
	} {
		if got := PrivateURL(address); got != private {
			t.Errorf("PrivateURL(%q) = %v", address, got)
		}
	}
}
