package monitor

import (
	"strings"
	"testing"
)

// A MongoDB monitor that signs in, runs a command of its own and queries the reply: its settings are
// tidied and checked as a probe checks them, and compile to a module of the fifth protocol, so that an
// older probe neither gets it nor fails it.
func TestMongoDBCommand(t *testing.T) {
	m := Monitor{ID: "mongo", Type: TypeMongoDB, Target: "mongo.example.com", MongoDB: &MongoDB{TLS: true, Username: " probe ",
		PasswordFile: "mongo-password", AuthSource: " users ", Database: "shop", Command: ` {"dbStats": 1} `,
		JSONQuery: &JSONQuery{Path: "collections", Operator: ">", Value: "0"}}}
	m.Normalize()
	if err := m.Check(Known{}); err != nil {
		t.Fatal(err)
	}
	mod, err := m.Module()
	if err != nil || mod.Protocol() != 5 {
		t.Fatalf("module: %v", err)
	}
	if d := mod.MongoDB; d.Username != "probe" || d.AuthSource != "users" || d.Database != "shop" || d.Command != `{"dbStats": 1}` ||
		d.PasswordFile != "mongo-password" || d.JSONQuery == nil || d.JSONQuery.Operator != ">" || !d.TLS {
		t.Errorf("module: %+v", d)
	}
	c := m.Clone()
	c.MongoDB.JSONQuery.Value = "9"
	if m.MongoDB.JSONQuery.Value != "0" {
		t.Error("a clone shares the JSON query")
	}
	for want, d := range map[string]MongoDB{
		"mongodb.command":       {Command: `{"ping": }`},
		"mongodb.database":      {Command: `{"ping": 1}`, Database: "a.b"},
		"needs a username":      {PasswordFile: "pw"},
		"mongodb.password_file": {Username: "u", PasswordFile: "../pw"},
		"json_query.operator":   {JSONQuery: &JSONQuery{Path: "ok", Operator: "~", Value: "1"}},
		"mongodb.username":      {Username: strings.Repeat("u", 129)},
	} {
		bad := Monitor{ID: "a", Type: TypeMongoDB, Target: "mongo.example.com", MongoDB: &d}
		bad.Normalize()
		if err := bad.Check(Known{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
