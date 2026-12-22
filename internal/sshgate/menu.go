package sshgate

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// The menu: `ssh -p 17002 alice@beacon.example.com`, signing in with one's own name instead of a
// machine's, opens a list of the machines one may open a shell on. Type to search, move with the arrow
// keys (or type a number), Enter to connect, choosing the account when the rules allow several. The
// shell is a session like any other, recorded; when it ends, the menu is back. Without a terminal
// (ssh alice@beacon.example.com list) it prints the machines and how to reach each.

// menuTarget reports whether an SSH user name asks for the menu: the principal's own name.
func (g *Gate) menuTarget(who Actor, user string) bool {
	if who.Key == "" {
		return false
	}
	kind, name, _ := strings.Cut(who.Key, ":")
	return name != "" && user == name && (kind == "user" || kind == "agent" || kind == "token")
}

// menuItem is a machine in the menu, with the accounts one may open a shell as.
type menuItem struct {
	m        store.Machine
	accounts []store.MachineAccount
	where    string
}

// menuItems lists the machines who may open a shell on now, Telnet devices among them.
func (g *Gate) menuItems(who Actor) []menuItem {
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") {
		return nil
	}
	paths := store.GroupPaths(g.d.Store.MachineGroups())
	var out []menuItem
	for _, m := range g.d.Store.Machines() {
		var accounts []store.MachineAccount
		for _, a := range m.AccountList() {
			if p.Allows(m, a.Name) {
				accounts = append(accounts, a)
			}
		}
		if len(accounts) == 0 {
			continue
		}
		var where []string
		for _, gid := range m.Groups {
			where = append(where, paths[gid])
		}
		if m.Note != "" {
			where = append(where, m.Note)
		}
		if m.Connector() && g.connectors.get(m.Name) == nil {
			where = append([]string{"(not connected)"}, where...)
		}
		if m.Gateway != "" {
			where = append(where, "via "+m.Gateway)
		}
		out = append(out, menuItem{m: m, accounts: accounts, where: strings.Join(where, " · ")})
	}
	slices.SortFunc(out, func(a, b menuItem) int { return strings.Compare(a.m.Name, b.m.Name) })
	return out
}

// matches reports whether the item matches a search: a part of its name, an account, a label, a group
// or its note.
func (it menuItem) matches(q string) bool {
	q = strings.ToLower(q)
	if q == "" || strings.Contains(it.m.Name, q) || strings.Contains(strings.ToLower(it.where), q) {
		return true
	}
	for _, a := range it.accounts {
		if strings.Contains(a.Name, q) {
			return true
		}
	}
	for k, v := range it.m.Labels {
		if strings.Contains(strings.ToLower(k+"="+v), q) {
			return true
		}
	}
	return false
}

// serveMenu serves a connection signed in to the menu.
func (g *Gate) serveMenu(ctx context.Context, sc *ssh.ServerConn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request, who Actor) {
	untrack := g.track(func() { _ = sc.Close() }, who, "", nil)
	defer untrack()
	go func() {
		for r := range reqs {
			if r.WantReply {
				_ = r.Reply(r.Type == "keepalive@openssh.com", nil)
			}
		}
	}()
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" && g.databaseForward(ctx, nc, who) { // a database by its name (dbproxy.go)
			continue
		}
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.Prohibited, "choose a machine to forward ports to: ssh -L … MACHINE@"+g.PublicAddress()+
				", or forward to a database Beacon keeps the login of by its name on this connection: ssh -L PORT:DATABASE:PORT")
			continue
		}
		go g.menuSession(ctx, nc, who)
	}
}

// menuSession serves one session of the menu's connection.
func (g *Gate) menuSession(ctx context.Context, nc ssh.NewChannel, who Actor) {
	ch, reqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer func() { _ = ch.Close() }()
	events := make(chan ShellEvent, 64)
	var input struct { // whether the client's input has ended, which closes events: a new size may still come
		sync.Mutex
		ended bool
	}
	var size struct {
		sync.Mutex
		cols, rows int
	}
	size.cols, size.rows = 80, 24
	start := make(chan string, 1)
	go func() {
		started := false
		for r := range reqs {
			ok := false
			switch r.Type {
			case "pty-req":
				var p struct {
					Term                 string
					Cols, Rows, Wpx, Hpx uint32
					Modes                string
				}
				if ssh.Unmarshal(r.Payload, &p) == nil {
					size.Lock()
					size.cols, size.rows = clampTermSize(int(p.Cols), int(p.Rows))
					size.Unlock()
					ok = true
				}
			case "window-change":
				var p struct{ Cols, Rows, Wpx, Hpx uint32 }
				if ssh.Unmarshal(r.Payload, &p) == nil {
					c, rr := clampTermSize(int(p.Cols), int(p.Rows))
					size.Lock()
					size.cols, size.rows = c, rr
					size.Unlock()
					input.Lock()
					if !input.ended {
						select {
						case events <- ShellEvent{Resize: true, Cols: c, Rows: rr}:
						default:
						}
					}
					input.Unlock()
				}
			case "shell", "exec":
				if !started {
					started, ok = true, true
					var p struct{ Command string }
					_ = ssh.Unmarshal(r.Payload, &p)
					if r.Type == "shell" {
						p.Command = "\x00menu"
					}
					start <- p.Command
				}
			}
			if r.WantReply {
				_ = r.Reply(ok, nil)
			}
		}
		close(start)
	}()
	command, ok := <-start
	if !ok {
		return
	}
	exit := func(code uint32) {
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{code}))
	}
	if command != "\x00menu" {
		_, _ = ch.Write([]byte(g.menuList(who)))
		exit(0)
		return
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ch.Read(buf)
			if n > 0 {
				events <- ShellEvent{Input: append([]byte(nil), buf[:n]...)}
			}
			if err != nil {
				input.Lock()
				input.ended = true
				close(events)
				input.Unlock()
				return
			}
		}
	}()
	dims := func() (int, int) {
		size.Lock()
		defer size.Unlock()
		return size.cols, size.rows
	}
	m := &menu{g: g, who: who, out: ch, events: events, dims: dims}
	m.run(ctx)
	exit(0)
}

// menuList is the menu without a terminal: each machine and how to reach it.
func (g *Gate) menuList(who Actor) string {
	items := g.menuItems(who)
	var b strings.Builder
	if len(items) == 0 {
		b.WriteString("You may open a shell on no machine.\n")
		return b.String()
	}
	host := g.PublicAddress()
	fmt.Fprintf(&b, "Machines you may open a shell on (%d):\n", len(items))
	for i, it := range items {
		var accounts []string
		for _, a := range it.accounts {
			accounts = append(accounts, a.Name)
		}
		fmt.Fprintf(&b, "%3d  %-24s %-24s %s\n", i+1, it.m.Name, strings.Join(accounts, ","), it.where)
	}
	if h, port, ok := strings.Cut(host, ":"); ok {
		fmt.Fprintf(&b, "\nssh -p %s ACCOUNT@MACHINE@%s, or MACHINE@%s for the default account\n", port, h, h)
	}
	return b.String()
}

// menu is the interactive menu on one terminal.
type menu struct {
	g      *Gate
	who    Actor
	out    interface{ Write([]byte) (int, error) }
	events chan ShellEvent
	dims   func() (int, int)

	query  string
	sel    int
	top    int
	status string
}

const (
	clearScreen = "\x1b[H\x1b[2J"
	inverse     = "\x1b[7m"
	dim         = "\x1b[2m"
	normal      = "\x1b[0m"
)

// shown is the items the search leaves: all of them for a number, which picks one on Enter.
func (m *menu) shown(items []menuItem) []menuItem {
	if _, err := strconv.Atoi(m.query); err == nil {
		return items
	}
	var out []menuItem
	for _, it := range items {
		if it.matches(m.query) {
			out = append(out, it)
		}
	}
	return out
}

func (m *menu) draw(items []menuItem) {
	cols, rows := m.dims()
	var b strings.Builder
	b.WriteString(clearScreen)
	fmt.Fprintf(&b, "Beacon · %s · machines you may open a shell on (%d)\r\n", m.who.Name, len(items))
	fmt.Fprintf(&b, "Search: %s\x1b[s\r\n\r\n", m.query)
	list := m.shown(items)
	room := max(rows-7, 3)
	if m.sel >= len(list) {
		m.sel = max(len(list)-1, 0)
	}
	if m.sel < m.top {
		m.top = m.sel
	}
	if m.sel >= m.top+room {
		m.top = m.sel - room + 1
	}
	if len(list) == 0 {
		b.WriteString(dim + "  No machine matches." + normal + "\r\n")
	}
	for i := m.top; i < len(list) && i < m.top+room; i++ {
		it := list[i]
		var accounts []string
		for _, a := range it.accounts {
			accounts = append(accounts, a.Name)
		}
		line := fmt.Sprintf(" %3d  %-22s %-20s %s", i+1, it.m.Name, strings.Join(accounts, ","), it.where)
		if r := []rune(line); len(r) > cols-1 {
			line = string(r[:max(cols-2, 10)]) + "…"
		}
		if i == m.sel {
			line = inverse + line + normal
		}
		b.WriteString(line + "\r\n")
	}
	b.WriteString("\r\n")
	if m.status != "" {
		b.WriteString(m.status + "\r\n")
	}
	b.WriteString(dim + "↑↓ choose · Enter connect · type to search or a number · Esc clear · q or Ctrl-D quit" + normal)
	b.WriteString("\x1b[u")
	_, _ = m.out.Write([]byte(b.String()))
}

// key is one key read from the terminal.
type key struct {
	r    rune
	name string // up, down, enter, back, esc, quit, clear
}

// keys splits what was typed into keys.
func keys(p []byte) []key {
	var out []key
	s := string(p)
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "\x1b[A"), strings.HasPrefix(s[i:], "\x1bOA"):
			out, i = append(out, key{name: "up"}), i+3
		case strings.HasPrefix(s[i:], "\x1b[B"), strings.HasPrefix(s[i:], "\x1bOB"):
			out, i = append(out, key{name: "down"}), i+3
		case s[i] == 0x1b:
			j := i + 1
			if j < len(s) && (s[j] == '[' || s[j] == 'O') { // another sequence: skip it
				j++
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				i = j + 1
				continue
			}
			out, i = append(out, key{name: "esc"}), i+1
		case s[i] == '\r' || s[i] == '\n':
			out, i = append(out, key{name: "enter"}), i+1
		case s[i] == 0x7f || s[i] == 0x08:
			out, i = append(out, key{name: "back"}), i+1
		case s[i] == 0x04:
			out, i = append(out, key{name: "quit"}), i+1
		case s[i] == 0x03 || s[i] == 0x15:
			out, i = append(out, key{name: "clear"}), i+1
		case s[i] == 0x10:
			out, i = append(out, key{name: "up"}), i+1
		case s[i] == 0x0e:
			out, i = append(out, key{name: "down"}), i+1
		case s[i] < 0x20:
			i++
		default:
			r := []rune(s[i:])[0]
			out, i = append(out, key{r: r}), i+len(string(r))
		}
	}
	return out
}

// run shows the menu until the person quits or the connection ends.
func (m *menu) run(ctx context.Context) {
	for {
		items := m.g.menuItems(m.who)
		m.draw(items)
		ev, ok := <-m.events
		if !ok || ctx.Err() != nil {
			return
		}
		if ev.Resize {
			continue
		}
		list := m.shown(items)
		for _, k := range keys(ev.Input) {
			switch k.name {
			case "up":
				m.sel = max(m.sel-1, 0)
			case "down":
				m.sel = min(m.sel+1, max(len(list)-1, 0))
			case "back":
				if r := []rune(m.query); len(r) > 0 {
					m.query = string(r[:len(r)-1])
				}
				m.sel, m.top = 0, 0
			case "esc", "clear":
				m.query, m.sel, m.top = "", 0, 0
			case "quit":
				if m.query == "" {
					_, _ = m.out.Write([]byte(clearScreen))
					return
				}
				m.query = ""
			case "enter":
				if n, err := strconv.Atoi(m.query); err == nil && n >= 1 && n <= len(list) {
					m.sel = n - 1
				}
				if m.sel < len(list) {
					if !m.connect(ctx, list[m.sel]) {
						return
					}
				}
				m.query = ""
			default:
				if k.r == 'q' && m.query == "" {
					_, _ = m.out.Write([]byte(clearScreen))
					return
				}
				m.query += string(k.r)
				m.sel, m.top = 0, 0
			}
		}
	}
}

// chooseAccount asks which account to open the shell as, when the rules allow several; "" when the
// person goes back.
func (m *menu) chooseAccount(it menuItem) (string, bool) {
	if len(it.accounts) == 1 {
		return it.accounts[0].Name, true
	}
	sel := 0
	for {
		var b strings.Builder
		b.WriteString(clearScreen)
		fmt.Fprintf(&b, "Beacon · %s · which account on %s?\r\n\r\n", m.who.Name, it.m.Name)
		for i, a := range it.accounts {
			line := fmt.Sprintf(" %3d  %-20s %s", i+1, a.Name, a.Note)
			if i == sel {
				line = inverse + line + normal
			}
			b.WriteString(line + "\r\n")
		}
		b.WriteString("\r\n" + dim + "↑↓ choose · Enter connect · a number · Esc back" + normal)
		_, _ = m.out.Write([]byte(b.String()))
		ev, ok := <-m.events
		if !ok {
			return "", false
		}
		for _, k := range keys(ev.Input) {
			switch {
			case k.name == "up":
				sel = max(sel-1, 0)
			case k.name == "down":
				sel = min(sel+1, len(it.accounts)-1)
			case k.name == "enter":
				return it.accounts[sel].Name, true
			case k.name == "esc" || k.name == "clear" || k.name == "quit":
				return "", true
			case k.r >= '1' && k.r <= '9' && int(k.r-'0') <= len(it.accounts):
				return it.accounts[k.r-'1'].Name, true
			}
		}
	}
}

// connect opens a shell on the item's machine, and reports whether the connection is still there
// afterwards.
func (m *menu) connect(ctx context.Context, it menuItem) bool {
	account, ok := m.chooseAccount(it)
	if !ok {
		return false
	}
	if account == "" {
		return true
	}
	cols, rows := m.dims()
	_, _ = m.out.Write([]byte(clearScreen + fmt.Sprintf("Connecting to %s as %s …\r\n", it.m.Name, account)))
	var outMu sync.Mutex
	t, err := m.g.InteractiveShell(ctx, m.who, it.m.Name, ShellIO{Cols: cols, Rows: rows, Account: account, Events: m.events,
		Output: func(p []byte) error {
			outMu.Lock()
			defer outMu.Unlock()
			_, werr := m.out.Write(p)
			return werr
		}})
	switch {
	case err != nil:
		m.status = "beacon: " + err.Error()
	case t.ID != "":
		m.status = fmt.Sprintf("The session on %s as %s ended (%s).", it.m.Name, account, t.ID)
	}
	return ctx.Err() == nil
}
