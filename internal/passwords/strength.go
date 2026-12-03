// Package passwords is what Beacon knows about passwords, for the vault and for people's sign-in: the
// EFF word list the generator draws passphrases from, an estimate of how hard a password is to guess
// (Strength), an owner's rules for new sign-in passwords (Rules), and the check against known breaches
// through Have I Been Pwned's range API (Breaches), which sends only five hexadecimal digits of a
// password's SHA-1 out of Beacon.
package passwords

import (
	_ "embed"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// The EFF large word list (CC BY 3.0 US, Electronic Frontier Foundation): see NOTICE.
//
//go:embed wordlist/eff_large.txt
var effLarge string

// Words is the EFF large word list: 7776 words, for passphrases.
var Words = sync.OnceValue(func() []string { return strings.Fields(effLarge) })

var commonPasswords = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(`123456 123456789 12345678 password qwerty 12345 qwerty123 1q2w3e 1234567 111111
		1234567890 123123 abc123 password1 iloveyou 000000 qwertyuiop 654321 666666 dragon monkey letmein football
		baseball welcome admin login master sunshine princess shadow superman michael trustno1 starwars passw0rd
		zaq12wsx asdfghjkl asdf1234 hello123 freedom whatever qazwsx changeme secret root toor default guest
		administrator p@ssw0rd p@ssword summer winter spring autumn hunter2 computer internet mustang jordan23
		killer charlie batman access flower hottie loveme zxcvbnm 987654321 123321 112233 121212 7777777 1qaz2wsx`) {
		m[p] = true
	}
	return m
})

var effSet = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{}
	for _, w := range Words() {
		m[w] = true
	}
	return m
})

// Strength scores a password from 0 (guessed at once) to 4 (strong), estimating the guesses an attacker
// with a dictionary and the common patterns needs; hints (a username, an item's name, addresses) count
// as known words.
func Strength(password string, hints ...string) int {
	bits := guessBits(password, hints)
	switch {
	case bits < 20:
		return 0
	case bits < 30:
		return 1
	case bits < 45:
		return 2
	case bits < 64:
		return 3
	}
	return 4
}

func guessBits(password string, hints []string) float64 {
	lower := strings.ToLower(password)
	if commonPasswords()[lower] || len(password) < 4 {
		return 0
	}
	known := map[string]bool{}
	for _, h := range hints {
		for _, w := range strings.FieldsFunc(strings.ToLower(h), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if len(w) >= 3 {
				known[w] = true
			}
		}
	}
	// split into runs of letters, digits and the rest; score each run by the cheapest way to guess it
	var tokens []string
	var kinds []int
	kindOf := func(r rune) int {
		switch {
		case unicode.IsLetter(r):
			return 0
		case unicode.IsDigit(r):
			return 1
		}
		return 2
	}
	for _, r := range password {
		k := kindOf(r)
		if n := len(tokens); n > 0 && kinds[n-1] == k {
			tokens[n-1] += string(r)
		} else {
			tokens, kinds = append(tokens, string(r)), append(kinds, k)
		}
	}
	bits := math.Log2(float64(len(tokens)) + 1) // where the parts go
	for i, tok := range tokens {
		bits += tokenBits(tok, kinds[i], known)
	}
	return bits
}

func tokenBits(tok string, kind int, known map[string]bool) float64 {
	low := strings.ToLower(tok)
	n := float64(len([]rune(tok)))
	if repeated(low) {
		return math.Log2(n*20 + 1)
	}
	if sequential(low) {
		return math.Log2(n * 40)
	}
	switch kind {
	case 0:
		caps := 0.0
		if tok != low {
			caps = 1
			if strings.ToUpper(tok) != tok && strings.ToUpper(tok[:1])+low[1:] != tok {
				caps = n / 2
			}
		}
		switch {
		case known[low] || commonPasswords()[low]:
			return 4 + caps
		case effSet()[low]:
			return math.Log2(float64(len(Words()))) + caps
		case leetWord(low):
			return math.Log2(float64(len(Words()))) + 2 + caps
		}
		return n*math.Log2(26) + caps
	case 1:
		if v, err := strconv.Atoi(tok); err == nil && len(tok) == 4 && v >= 1900 && v <= 2099 {
			return math.Log2(200)
		}
		if known[low] {
			return 4
		}
		return n * math.Log2(10)
	}
	return n * math.Log2(33)
}

func repeated(s string) bool {
	if len(s) < 3 {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] != s[0] {
			return false
		}
	}
	return true
}

func sequential(s string) bool {
	if len(s) < 3 {
		return false
	}
	for _, row := range []string{"abcdefghijklmnopqrstuvwxyz", "0123456789", "qwertyuiop", "asdfghjkl", "zxcvbnm", "1qaz2wsx3edc"} {
		if strings.Contains(row, s) || strings.Contains(reverse(row), s) {
			return true
		}
	}
	return false
}

func reverse(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

func leetWord(s string) bool {
	plain := strings.NewReplacer("0", "o", "1", "l", "3", "e", "4", "a", "5", "s", "7", "t", "@", "a", "$", "s").Replace(s)
	return plain != s && (effSet()[plain] || commonPasswords()[plain])
}
