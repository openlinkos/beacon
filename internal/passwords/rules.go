package passwords

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

// Rules are an owner's rules for new sign-in passwords (the setting security.password), beyond what
// Beacon always asks of one (at least ten characters, not the username, not one of the commonest): a
// least length, a least number of the four kinds of character, a least strength by Strength, and none
// found in known breaches. The zero value, and Default, ask nothing more.
type Rules struct {
	// MinLength is the fewest characters a password has: MinLength to MaxLength.
	MinLength int `json:"min_length"`
	// MinKinds is how many of the four kinds of character (lower case, upper case, digits, symbols) a
	// password has at least: 0 to 4.
	MinKinds int `json:"min_character_kinds"`
	// MinStrength is the least Strength a password has: 0 to 4.
	MinStrength int `json:"min_strength"`
	// RefuseBreached refuses a password found in known breaches, asking Have I Been Pwned's range API
	// (Breaches). Off unless an owner switches it on.
	RefuseBreached bool `json:"refuse_breached"`
}

// The bounds of Rules.MinLength: Beacon's own least length, and the most the rules may ask.
const (
	MinLength = 10
	MaxLength = 128
)

// Default are the rules that ask nothing more than Beacon always does.
var Default = Rules{MinLength: MinLength}

// Normal is r within its bounds: a least length of MinLength to MaxLength, and 0 to 4 kinds and
// strength.
func (r Rules) Normal() Rules {
	r.MinLength = min(max(r.MinLength, MinLength), MaxLength)
	r.MinKinds = min(max(r.MinKinds, 0), 4)
	r.MinStrength = min(max(r.MinStrength, 0), 4)
	return r
}

// IsDefault reports whether r asks nothing more than Beacon always does.
func (r Rules) IsDefault() bool { return r.Normal() == Default }

// Fingerprint names the rules, so that what was found of a password under them can be told apart from
// what the rules in force would find.
func (r Rules) Fingerprint() string {
	r = r.Normal()
	return fmt.Sprintf("length=%d,kinds=%d,strength=%d,breached=%t", r.MinLength, r.MinKinds, r.MinStrength, r.RefuseBreached)
}

// The rules, as a RuleError names the one a password breaks.
const (
	RuleLength   = "length"
	RuleKinds    = "kinds"
	RuleStrength = "strength"
	RuleBreached = "breached"
)

// RuleError says which rule a password breaks: what the rule asks (Want) and what the password has
// (Got), never the password.
type RuleError struct {
	Rule      string
	Want, Got int
}

func (e *RuleError) Error() string {
	switch e.Rule {
	case RuleLength:
		return fmt.Sprintf("the password is shorter than the %d characters the sign-in password rules ask for", e.Want)
	case RuleKinds:
		return fmt.Sprintf("the password has %d of the four kinds of character (lower case, upper case, digits, symbols); the sign-in password rules ask for %d", e.Got, e.Want)
	case RuleStrength:
		return fmt.Sprintf("the password is too easy to guess: its strength is %d of 4, and the sign-in password rules ask for at least %d", e.Got, e.Want)
	case RuleBreached:
		return "the password appears in known data breaches (Have I Been Pwned); choose another"
	}
	return "the password breaks the sign-in password rules"
}

// Kinds counts the kinds of character in password: lower case, upper case, digits, and symbols, which
// are all the others (a space and letters without case among them).
func Kinds(password string) int {
	var lower, upper, digit, symbol bool
	for _, r := range password {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			symbol = true
		}
	}
	n := 0
	for _, has := range []bool{lower, upper, digit, symbol} {
		if has {
			n++
		}
	}
	return n
}

// Check says which of the rules that need nothing outside Beacon password breaks, or nil: its length in
// characters, its kinds of character, then its strength, for which hints (such as the username) count
// as known words. Whether it is in known breaches is Breaches' to say.
func (r Rules) Check(password string, hints ...string) error {
	r = r.Normal()
	if n := utf8.RuneCountInString(password); n < r.MinLength {
		return &RuleError{Rule: RuleLength, Want: r.MinLength, Got: n}
	}
	if k := Kinds(password); k < r.MinKinds {
		return &RuleError{Rule: RuleKinds, Want: r.MinKinds, Got: k}
	}
	if r.MinStrength > 0 {
		if s := Strength(password, hints...); s < r.MinStrength {
			return &RuleError{Rule: RuleStrength, Want: r.MinStrength, Got: s}
		}
	}
	return nil
}
