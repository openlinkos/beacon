package notify

import "testing"

func TestValidWebhookURL(t *testing.T) {
	for _, endpoint := range []string{
		"http://notify:8080/receiver?token=fixture",
		"https://notify.example.com/path%23segment",
		"http://127.0.0.1",
		"http://[::1]:8080/hook",
	} {
		if !ValidWebhookURL(endpoint) {
			t.Errorf("valid endpoint rejected: %q", endpoint)
		}
	}
	for _, endpoint := range []string{
		"",
		"/receiver",
		"//notify.example.com/receiver",
		"ftp://notify.example.com/receiver",
		"http:notify.example.com",
		"http://:8080/receiver",
		"http://notify.example.com:",
		"http://notify.example.com:0",
		"http://notify.example.com:65536",
		"http://notify.example.com:bad",
		"http://::1",
		"http://[notify.example.com]",
		"https://key@notify.example.com/receiver",
		"https://user:password@notify.example.com/receiver",
		"https://notify.example.com/receiver#fragment",
		"https://notify.example.com/receiver#",
		"https://notify.example.com/receiver with space",
		"http://notify.example.com/%zz",
	} {
		if ValidWebhookURL(endpoint) {
			t.Errorf("invalid endpoint accepted: %q", endpoint)
		}
	}
}

// The receiver checks this signature of the exact bytes it got (docs/reference/webhooks.md).
func TestSignWebhook(t *testing.T) {
	const want = "sha256=cc561662fbe08835ae247605238dd757474f0fda737b18c5c4e3ecbc81fa44c3"
	if got := SignWebhook("fixture-secret", []byte("{\"title\":\"Fixture alert\"}\n")); got != want {
		t.Errorf("the signature is %s", got)
	}
}
