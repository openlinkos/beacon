package atrest

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func TestHolds(t *testing.T) {
	const secret = `pa"ss>wörd?~`
	for before := range 7 {
		for after := range 4 {
			plain := strings.Repeat("a", before) + secret + strings.Repeat("z", after)
			record, err := json.Marshal(map[string]any{"text": plain, "n": 1})
			if err != nil {
				t.Fatal(err)
			}
			bytes, err := json.Marshal(map[string]any{"sealed": []byte(plain)})
			if err != nil {
				t.Fatal(err)
			}
			for form, data := range map[string]string{"as it is": plain, "as JSON's text": string(record), "as JSON's bytes": string(bytes),
				"in base64 for a URL": base64.RawURLEncoding.EncodeToString([]byte(plain)), "in hexadecimal": hex.EncodeToString([]byte(plain))} {
				if !Holds([]byte(data), secret) {
					t.Errorf("%d before and %d after, %s: not found in %s", before, after, form, data)
				}
				if Holds([]byte(data), secret+"!") || Holds([]byte(data), "") {
					t.Errorf("%s: another is found in %s", form, data)
				}
			}
		}
	}
}
