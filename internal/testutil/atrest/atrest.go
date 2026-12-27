// Package atrest looks for a secret in what is stored, in every form it can have there. JSON writes bytes in
// base64: a search of a stored record for the secret as it is finds nothing, sealed or not.
package atrest

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// Holds reports whether data has secret: as it is, as JSON writes it, in hexadecimal, or in base64 wherever
// it begins there.
func Holds(data []byte, secret string) bool {
	if secret == "" {
		return false
	}
	quoted, _ := json.Marshal(secret)
	for _, form := range [][]byte{[]byte(secret), quoted[1 : len(quoted)-1], []byte(hex.EncodeToString([]byte(secret)))} {
		if bytes.Contains(data, form) {
			return true
		}
	}
	std := bytes.ReplaceAll(bytes.ReplaceAll(data, []byte("-"), []byte("+")), []byte("_"), []byte("/"))
	for before := range 3 { // three bytes are four characters: what stands before it moves it
		text := base64.RawStdEncoding.EncodeToString(append(make([]byte, before), secret...))
		own := text[(before*8+5)/6 : (before+len(secret))*8/6] // the characters of the secret alone
		if own != "" && bytes.Contains(std, []byte(own)) {
			return true
		}
	}
	return false
}

// Database lists the records of a store's database that hold secret, as bucket/key.
func Database(t testing.TB, db interface{ Handle() *sql.DB }, secret string) []string {
	t.Helper()
	rows, err := db.Handle().Query("SELECT bucket, k, v FROM kv ORDER BY bucket, k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	n := 0
	for ; rows.Next(); n++ {
		var bucket string
		var k, v []byte
		if err := rows.Scan(&bucket, &k, &v); err != nil {
			t.Fatal(err)
		}
		if Holds(k, secret) || Holds(v, secret) {
			out = append(out, bucket+"/"+string(bytes.ReplaceAll(k, []byte{0}, []byte("|"))))
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("the database is empty: nothing to look through")
	}
	return out
}
