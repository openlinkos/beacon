package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// plainDetails are the actions of the operation log whose detail anyone who reads the log may read: names,
// numbers, states and settings, never what was typed on a machine, a file's path, a statement or a
// request. An action of any other kind is classed in session_audit.go (hiddenDetails, askedActions).
var plainDetails = []string{
	"access_request", "access_request_grant", "access_request_refuse", "access_request_withdraw", "access_rule_add", "access_rule_migrate", "access_rule_remove", "access_rule_update", "ack", "add_note",
	"agent_callback_failed", "agent_callback_set", "agent_callback_test", "agent_create", "agent_delete", "agent_disable", "agent_enable", "agent_hook_test", "agent_token", "agent_update", "alert_export", "channel_add", "channel_change",
	"channel_give_up", "channel_remove", "channel_test", "cluster_add", "cluster_check", "cluster_remove",
	"cluster_replace", "cluster_update", "collection_set", "collector_install", "collector_installed", "collector_remove", "collector_removed",
	"command_rules_remove", "config_delete", "config_import", "config_put",
	"config_revert", "connection_token_create", "connection_token_revoke", "connection_token_use", "console_sign_in",
	"console_sign_out", "create_token", "database_add", "database_check", "database_login_clear",
	"database_login_set", "database_remove", "database_replace", "database_update", "drill", "end_maintenance",
	"end_alert", "enroll", "enroll_rotate", "expire_silence", "extension_connect", "extension_disconnect", "feishu_app_start", "feishu_app_stop", "group_create",
	"group_delete", "group_member_add", "group_member_remove", "group_update", "healing_not_run", "input_decline", "input_fill", "input_request",
	"machine_access_end", "machine_access_migrate", "machine_add", "machine_connector", "machine_group_add",
	"machine_group_remove", "machine_group_update", "machine_host_key", "machine_host_key_refused", "machine_import",
	"machine_login_clear", "machine_login_set", "machine_restore", "machine_setup", "machine_ssh_check", "machine_update",
	"mail_give_up", "mail_test", "maintenance", "maintenance_update", "migrate", "monitor_clear_stats", "name_forget", "note",
	"notify_people", "oauth_allow", "oauth_deny", "oauth_replay", "oauth_revoke", "preferences", "probe_now",
	"push_token", "push_token_rotate", "pushover_cancel", "raise_alert", "remembered_device_add", "remembered_device_remove",
	"report_agent_run", "revoke_page_links", "revoke_token", "settings.update", "setup", "setup_link", "silence",
	"ssh_key_add", "ssh_key_remove", "ssh_refused", "ssh_share", "ssh_share_end", "ssh_share_join", "ssh_share_leave",
	"ssh_share_remove", "ssh_terminate", "takeover", "token_claim", "token_lifetime", "token_machines",
	"token_renew", "token_ssh_key_add", "token_ssh_key_remove", "two_factor_disable", "two_factor_email_disable",
	"two_factor_email_enable", "two_factor_enable", "two_factor_recovery_codes", "two_factor_replace",
	"two_factor_reset", "user_delete", "user_email", "user_email_confirm", "user_invite", "user_invite_withdraw",
	"user_join", "user_profile", "user_reset_link", "user_reset_withdraw", "user_role", "user_sessions_end",
	"wake_agent", "webauthn_add", "webauthn_remove",
}

// namedAfter are the actions named after something read at run time, by how the action begins: a session's
// kind, or what a change of the configuration did.
var namedAfter = map[string][]string{
	"ssh_":    {"exec", "shell", "file", "sftp", "subsystem", "forward"},
	"telnet_": {"shell", "exec"},
	"config_": {"put", "delete", "revert", "import"},
}

// TestAuditDetailsAreClassed reads every place in the code that writes to the operation log: an action with
// a detail is either withheld from those who may not read what it is about, or in plainDetails, where no
// detail holds a command, a path or a statement. A new action fails it until someone has said which.
func TestAuditDetailsAreClassed(t *testing.T) {
	e := newEnv(t)
	hidden := e.b.hiddenDetails(store.Principal{Scopes: []string{"status:read"}})
	withheld := func(action string) bool {
		if slices.ContainsFunc(askedActions, func(prefix string) bool { return strings.HasPrefix(action, prefix) }) {
			return true
		}
		for _, h := range hidden {
			if h.Hides(action, "edge-1", time.Now()) {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for _, w := range auditWrites(t) {
		for _, action := range w.actions {
			seen[action] = true
			switch {
			case withheld(action):
			case !slices.Contains(plainDetails, action):
				t.Errorf("%s: %q has a detail that anyone with status:read reads, in the log and its search: class it in session_audit.go, or name it in plainDetails when it holds no command, path or statement", w.at, action)
			case w.tells != "":
				t.Errorf("%s: %q is in plainDetails and its detail holds %s", w.at, action, w.tells)
			}
		}
	}
	for _, action := range plainDetails {
		if !seen[action] || withheld(action) {
			t.Errorf("plainDetails names %q, which nothing writes with a detail or which is withheld", action)
		}
	}
}

// chosenByPeople are the actions a press in a chat names (Bridge.act), written by auditAct.
var chosenByPeople = []string{"ack", "note", "silence"}

type auditWrite struct {
	at      string
	actions []string
	tells   string // the field of its detail that holds what was run
}

// auditWrites finds the entries of the operation log written in the code (composite literals with an
// Actor, an Action and a Detail, and an action set afterwards), with the actions each may have.
func auditWrites(t *testing.T) (out []auditWrite) {
	t.Helper()
	fset := token.NewFileSet()
	pkgs := map[string][]*ast.File{}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err == nil {
				pkgs[filepath.Dir(path)] = append(pkgs[filepath.Dir(path)], f)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	place := func(n ast.Node) string {
		return strings.TrimPrefix(fset.Position(n.Pos()).String(), root+string(filepath.Separator))
	}
	consts := map[string]string{} // the string constants of every package, by name
	for _, files := range pkgs {
		for _, f := range files {
			for _, d := range f.Decls {
				if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
					for _, s := range g.Specs {
						v := s.(*ast.ValueSpec)
						for i := range v.Values {
							if text, ok := literal(v.Values[i]); ok {
								consts[v.Names[i].Name] = text
							}
						}
					}
				}
			}
		}
	}
	var every []*ast.File
	for _, files := range pkgs {
		every = append(every, files...)
	}
	for _, dir := range slices.Sorted(maps.Keys(pkgs)) {
		r := resolver{files: pkgs[dir], every: every, consts: consts}
		for _, f := range pkgs[dir] {
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if set, ok := n.(*ast.AssignStmt); ok && len(set.Lhs) == len(set.Rhs) { // audit.Action, audit.Detail = …
						for i, l := range set.Lhs {
							s, ok := l.(*ast.SelectorExpr)
							if text, is := literal(set.Rhs[i]); ok && is && s.Sel.Name == "Action" && setsDetail(fn, s.X) {
								out = append(out, auditWrite{at: place(set), actions: []string{text}, tells: tells(fn, set)})
							}
						}
						return true
					}
					lit, ok := n.(*ast.CompositeLit)
					if !ok {
						return true
					}
					fields := map[string]ast.Expr{}
					for _, x := range lit.Elts {
						if kv, ok := x.(*ast.KeyValueExpr); ok {
							if k, ok := kv.Key.(*ast.Ident); ok {
								fields[k.Name] = kv.Value
							}
						}
					}
					if fields["Action"] == nil || fields["Actor"] == nil || fields["Detail"] == nil && !setsDetail(fn, nil) || copied(fields["Action"]) {
						return true
					}
					if fields["Detail"] == nil { // set afterwards
						fields["Detail"] = lit
					}
					w := auditWrite{at: place(lit), actions: r.values(fn, fields["Action"], 0), tells: tells(fn, fields["Detail"])}
					if fn.Name.Name == "auditAct" {
						w.actions = chosenByPeople
					}
					if len(w.actions) == 0 {
						t.Errorf("%s: cannot tell its action", w.at)
					}
					out = append(out, w)
					return true
				})
			}
		}
	}
	if len(out) < 80 {
		t.Fatalf("found only %d places that write to the log", len(out))
	}
	return out
}

// setsDetail reports whether fn sets the detail of of, a variable (nil: of any), once it is made.
func setsDetail(fn *ast.FuncDecl, of ast.Expr) (found bool) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if set, ok := n.(*ast.AssignStmt); ok {
			for _, l := range set.Lhs {
				s, ok := l.(*ast.SelectorExpr)
				if !ok || s.Sel.Name != "Detail" {
					continue
				}
				a, _ := of.(*ast.Ident)
				b, _ := s.X.(*ast.Ident)
				found = found || of == nil || a != nil && b != nil && a.Name == b.Name
			}
		}
		return !found
	})
	return found
}

// copied reports whether an action is another record's own (e.Action, r.Kind, clip(e.Result, 32)): a
// record turned from one form into another, or one of another table.
func copied(x ast.Expr) bool {
	if c, ok := x.(*ast.CallExpr); ok && len(c.Args) > 0 {
		x = c.Args[0]
	}
	s, ok := x.(*ast.SelectorExpr)
	return ok && slices.Contains([]string{"Action", "Kind", "Operation", "Result"}, s.Sel.Name)
}

// tells names a field in a detail that holds what was run or where, in the expression itself or in what
// its variables are given in fn.
func tells(fn *ast.FuncDecl, detail ast.Node) (field string) {
	names := map[string]bool{}
	look := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if slices.Contains([]string{"Command", "Statement", "SQL", "Path", "Cwd", "Body", "Output", "Input"}, n.Sel.Name) {
				field = n.Sel.Name
			}
		case *ast.Ident:
			names[n.Name] = true
		}
		return field == ""
	}
	ast.Inspect(detail, look)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if set, ok := n.(*ast.AssignStmt); ok {
			for i, l := range set.Lhs {
				if id, ok := l.(*ast.Ident); ok && names[id.Name] && len(set.Rhs) == len(set.Lhs) {
					if _, made := set.Rhs[i].(*ast.CompositeLit); !made { // a record, of which the detail takes a field
						ast.Inspect(set.Rhs[i], look)
					}
				}
			}
		}
		return field == ""
	})
	return field
}

func literal(x ast.Expr) (string, bool) {
	b, ok := x.(*ast.BasicLit)
	if !ok || b.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}

// resolver finds the texts an expression may have, within one package.
type resolver struct {
	files  []*ast.File // its own
	every  []*ast.File // and every other's, whose calls of what it exports count too
	consts map[string]string
}

func (r resolver) values(fn *ast.FuncDecl, x ast.Expr, depth int) (out []string) {
	if depth > 4 {
		return nil
	}
	if s, ok := literal(x); ok {
		return []string{s}
	}
	switch x := x.(type) {
	case *ast.SelectorExpr:
		if s, ok := r.consts[x.Sel.Name]; ok {
			return []string{s}
		}
	case *ast.BinaryExpr: // "config_" + what, what + "_refused"
		left, right := r.values(fn, x.X, depth+1), r.values(fn, x.Y, depth+1)
		if len(right) == 0 && len(left) == 1 {
			right = namedAfter[left[0]]
		}
		for _, a := range left {
			for _, b := range right {
				out = append(out, a+b)
			}
		}
	case *ast.CallExpr: // a function that names the action
		if name, ok := x.Fun.(*ast.Ident); ok {
			funcs(r.files, func(f *ast.FuncDecl) {
				if f.Name.Name == name.Name && f.Recv == nil {
					ast.Inspect(f.Body, func(n ast.Node) bool {
						if ret, ok := n.(*ast.ReturnStmt); ok && len(ret.Results) > 0 {
							out = append(out, r.values(f, ret.Results[0], depth+1)...)
						}
						return true
					})
				}
			})
		}
	case *ast.Ident:
		if s, ok := r.consts[x.Name]; ok {
			return []string{s}
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					id, ok := l.(*ast.Ident)
					if !ok || id.Name != x.Name || len(n.Rhs) != len(n.Lhs) {
						continue
					}
					if n.Tok == token.ADD_ASSIGN { // action += "_refused"
						more := r.values(fn, n.Rhs[i], depth+1)
						for _, a := range slices.Clone(out) {
							for _, b := range more {
								out = append(out, a+b)
							}
						}
						continue
					}
					out = append(out, r.values(fn, n.Rhs[i], depth+1)...)
				}
			case *ast.ValueSpec:
				for i, id := range n.Names {
					if id.Name == x.Name && i < len(n.Values) {
						out = append(out, r.values(fn, n.Values[i], depth+1)...)
					}
				}
			}
			return true
		})
		if at := parameter(fn, x.Name); at >= 0 { // what its callers pass
			from := r.files
			if fn.Name.IsExported() {
				from = r.every
			}
			funcs(from, func(f *ast.FuncDecl) {
				ast.Inspect(f.Body, func(n ast.Node) bool {
					c, ok := n.(*ast.CallExpr)
					if !ok || at >= len(c.Args) {
						return true
					}
					name := ""
					switch fun := c.Fun.(type) {
					case *ast.Ident:
						name = fun.Name
					case *ast.SelectorExpr:
						name = fun.Sel.Name
					}
					if name == fn.Name.Name {
						out = append(out, r.values(f, c.Args[at], depth+1)...)
					}
					return true
				})
			})
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func funcs(files []*ast.File, do func(*ast.FuncDecl)) {
	for _, f := range files {
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				do(fn)
			}
		}
	}
}

// parameter is the place of a parameter among fn's, or -1.
func parameter(fn *ast.FuncDecl, name string) int {
	at := 0
	for _, f := range fn.Type.Params.List {
		for _, n := range f.Names {
			if n.Name == name {
				return at
			}
			at++
		}
		if len(f.Names) == 0 {
			at++
		}
	}
	return -1
}
