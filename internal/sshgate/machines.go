package sshgate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

func newKey() (ssh.Signer, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(k)
}

// MachineView is a machine as the API shows it.
type MachineView struct {
	Name                string `json:"name"`
	Version             int64  `json:"metadata_version"`
	Registration        string `json:"-"`
	MonitorRegistration string `json:"registration,omitempty"`
	Address             string `json:"address"`
	// Gateway is the machine Beacon reaches it through (Address is then in the gateway's network);
	// GatewayFor lists the machines that go through it.
	Gateway    string   `json:"gateway,omitempty"`
	GatewayFor []string `json:"gateway_for,omitempty"`
	// Destination is where the logins of a Telnet device's accounts are sent, for who links one to a vault item.
	Destination string `json:"destination,omitempty"`
	// Protocol is ssh, or telnet for a Telnet device, which has a shell and no files, and no host key.
	Protocol string    `json:"protocol"`
	User     string    `json:"user"` // the default account
	HostKey  string    `json:"host_key_fingerprint"`
	Critical bool      `json:"critical,omitempty"`
	Note     string    `json:"note,omitempty"`
	Added    time.Time `json:"added"`
	AddedBy  string    `json:"added_by,omitempty"`
	// Accounts are the machine's accounts, the default first; Platform linux or other; Labels its
	// labels; Groups the IDs of the machine groups it sits in.
	Accounts []AccountView     `json:"accounts"`
	Platform string            `json:"platform"`
	Labels   map[string]string `json:"labels"`
	Groups   []string          `json:"groups"`
	// Databases are the ports behind it declared as databases, whose forwards have their statements
	// recorded; none declared, PostgreSQL's 5432 and MySQL's 3306 are read as theirs.
	Databases []store.MachineDatabase `json:"databases"`
	// Reachable says whether the caller reaches it through the channel; Access what the caller may do
	// there, account by account.
	Reachable bool                 `json:"reachable"`
	Access    []store.AccountGrant `json:"access"`
	// Connector says the machine connects out to the channel itself (behind NAT); Connected and
	// ConnectedSince say whether and since when it is connected right now. Both are left out for
	// machines Beacon dials.
	Connector      bool      `json:"connector,omitempty"`
	Connected      *bool     `json:"connected,omitempty"`
	ConnectedSince time.Time `json:"connected_since,omitzero"`
	// Connectivity is its last check, by Beacon every few minutes or by someone's Check SSH: its default
	// account's, or its latest until the default is checked; left out until it is first checked. Each
	// account has its own.
	Connectivity *Connectivity `json:"connectivity,omitempty"`
	// Collector is the machine's collector: its state and what it last said (collector.go); left out for a
	// Telnet device, which has none.
	Collector *collectors.View `json:"collector,omitempty"`
}

// AccountView is a machine's account as the API shows it. On a Telnet device, LoginSet says that Beacon
// keeps a login for it, which it signs in with; the login itself is never shown. Link says that it comes from a
// vault item, and whether it has the item's value. The prompts are those
// Beacon waits for, when they are not the defaults (telnet_login.go). Connectivity is its last check of
// SSH, and History, on the machine's own page, its checks in runs of the same outcome, oldest first: at
// most 50 runs, over 30 days.
type AccountView struct {
	store.MachineAccount
	LoginSet       bool                    `json:"login_set,omitempty"`
	Link           *vault.LinkView         `json:"link,omitempty"`
	LoginPrompt    string                  `json:"login_prompt,omitempty"`
	PasswordPrompt string                  `json:"password_prompt,omitempty"`
	ShellPrompt    string                  `json:"shell_prompt,omitempty"`
	Connectivity   *Connectivity           `json:"connectivity,omitempty"`
	History        []store.ConnectivityRun `json:"connectivity_history,omitempty"`
}

// accountViews are m's accounts as the API shows them.
func (g *Gate) accountViews(m store.Machine, links linkViews) []AccountView {
	var logins map[string]store.MachineLogin
	if m.Telnet() {
		logins = g.d.Store.MachineLogins(m.Name)
	}
	var out []AccountView
	for _, a := range m.AccountList() {
		v := AccountView{MachineAccount: a}
		if l, ok := logins[a.Name]; ok {
			v.LoginSet, v.LoginPrompt, v.PasswordPrompt, v.ShellPrompt = true, l.LoginPrompt, l.PasswordPrompt, l.ShellPrompt
			v.Link = links(placeID(m.Name, a.Name), l.Link)
		}
		out = append(out, v)
	}
	return out
}

// view is a machine as the API shows it to t, with what links says of its logins (linksFor).
func (g *Gate) view(m store.Machine, t store.Principal, links linkViews) MachineView {
	v := MachineView{Name: m.Name, Version: m.MetadataVersion, Address: m.Address, Gateway: m.Gateway, Protocol: m.ProtocolName(), User: m.User, HostKey: fingerprint(m.HostKey), Critical: m.Critical,
		Note: m.Note, Added: m.Added, AddedBy: m.AddedBy, Reachable: t.Reaches(m.Name), Registration: m.Registration(),
		Accounts: g.accountViews(m, links), Platform: m.PlatformName(), Labels: m.Labels, Groups: m.Groups, Access: t.Grants(m)}
	if m.Telnet() {
		v.Destination = loginGoes(m.Address, m.Gateway)
	}
	if v.Labels == nil {
		v.Labels = map[string]string{}
	}
	if v.Groups == nil {
		v.Groups = []string{}
	}
	if v.Databases = m.Databases; v.Databases == nil {
		v.Databases = []store.MachineDatabase{}
	}
	if v.Access == nil {
		v.Access = []store.AccountGrant{}
	}
	v.Reachable = v.Reachable && len(v.Access) > 0
	if v.Reachable && t.Has("config:write") && t.Has("machines:write") {
		v.MonitorRegistration = v.Registration
	}
	if m.Connector() {
		v.Connector = true
		connected := false
		if c := g.connectors.get(m.Name); c != nil {
			connected, v.ConnectedSince = true, c.since
		}
		v.Connected = &connected
	}
	return v
}

// Machines is the list of machines, and how the caller connects to them with its own ssh.
type Machines struct {
	Machines []MachineView `json:"machines"`
	// SSHConfig is an ssh_config(5) block for the machines the caller reaches, with the channel's host
	// key for known_hosts; empty without Address.
	SSHConfig  string `json:"ssh_config,omitempty"`
	KnownHosts string `json:"known_hosts,omitempty"`
	// Databases are the databases Beacon keeps the logins of that the caller may use (MCP's
	// list_machines; the API lists them at /api/v1/databases).
	Databases []DatabaseView `json:"databases,omitempty"`
	// MayAskFor are the clusters and databases the caller was not given and may ask for by name (MCP's
	// list_machines), when it is an agent that is shown the directory.
	MayAskFor *store.Directory `json:"may_ask_for,omitempty"`
	// AnsibleInventory is an Ansible inventory of Machines, when MCP's list_machines is asked for one
	// (ansible.go; the API answers it at /api/v1/machines?format=ansible).
	AnsibleInventory string `json:"ansible_inventory,omitempty"`
	// Users are the users on the machine MCP's list_machines names in users (users.go; the API reads
	// them at /api/v1/machines/{name}/users).
	Users *MachineUsers `json:"users,omitempty"`
}

func fingerprint(authorized string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorized))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// List returns the machines. address is where agents reach the channel (host:port), for the ssh
// configuration; it may be empty.
func (g *Gate) List(who Actor, address string) (Machines, error) {
	if g == nil {
		return Machines{}, ErrDisabled
	}
	t, _ := g.principal(who)
	out := Machines{Machines: []MachineView{}}
	ms := g.d.Store.Machines()
	slices.SortFunc(ms, func(a, b store.Machine) int { return strings.Compare(a.Name, b.Name) })
	users := map[string][]string{} // gateway: the machines that go through it, by name
	for _, m := range ms {
		if m.Gateway != "" {
			users[m.Gateway] = append(users[m.Gateway], m.Name)
		}
	}
	var cfg strings.Builder
	host, port, _ := net.SplitHostPort(address)
	checks := g.d.Store.MachineConnectivity()
	links := g.linksFor(who, PlaceTelnet)
	collector := g.collectorViews()
	for _, m := range ms {
		v := g.view(m, t, links)
		collector(&v)
		v.GatewayFor = users[m.Name]
		c, checked := checks[m.Name]
		withConnectivity(&v, c, checked, false)
		out.Machines = append(out.Machines, v)
		if v.Reachable && host != "" { // a Telnet device too: ssh opens its shell
			cfg.WriteString(sshHostConfig(m.Name, m.Name, host, port))
			cfg.WriteString("\n\n")
		}
	}
	if host != "" {
		out.SSHConfig = strings.TrimSuffix(cfg.String(), "\n")
		out.KnownHosts = "beacon " + g.HostKey()
	}
	return out, nil
}

// Store is the store the channel keeps its machines in.
func (g *Gate) Store() *store.Store { return g.d.Store }

// MachineDetail is one machine as its page shows it: the machine, how the caller connects to it with its
// own ssh (when it may), and what the machine needs to trust Beacon.
type MachineDetail struct {
	Machine    MachineView
	SSHConfig  string
	KnownHosts string
	Setup      string
	Connector  *ConnectorSetup
}

// Detail returns one machine for who; address is where agents reach the channel, for the ssh
// configuration.
func (g *Gate) Detail(who Actor, name, address string) (MachineDetail, error) {
	if g == nil {
		return MachineDetail{}, ErrDisabled
	}
	m, ok := g.d.Store.Machine(name)
	if !ok {
		return MachineDetail{}, fmt.Errorf("%w called %q", ErrNoMachine, name)
	}
	t, _ := g.principal(who)
	d := MachineDetail{Machine: g.view(m, t, g.linksFor(who, PlaceTelnet)), Setup: g.machineSetup(m)}
	if m.Connector() {
		d.Connector = g.connectorSetup(m)
	}
	d.Machine.GatewayFor = g.d.Store.GatewayUsers(m.Name)
	c, checked := g.d.Store.MachineConnectivity()[m.Name]
	withConnectivity(&d.Machine, c, checked, true)
	g.collectorViews()(&d.Machine)
	if len(d.Machine.GatewayFor) > 0 { // what its sshd must allow, said with what it needs
		note := g.gatewaySetupNote(m, d.Machine.GatewayFor)
		d.Setup = note + d.Setup
		if d.Connector != nil {
			d.Connector.Script = note + d.Connector.Script
		}
	}
	if host, port, err := net.SplitHostPort(address); err == nil && host != "" && d.Machine.Reachable {
		d.SSHConfig = sshHostConfig(m.Name, m.Name, host, port)
		d.KnownHosts = "beacon " + g.HostKey()
	}
	return d, nil
}

func sshHostConfig(alias, machine, host, port string) string {
	return fmt.Sprintf("Host %s\n  HostName %s\n  Port %s\n  User %s\n  HostKeyAlias beacon\n  SendEnv BEACON_RUN BEACON_REASON", alias, host, port, machine)
}

// PersonalConfigPath is the dedicated OpenSSH configuration file for the console's personal connection.
const PersonalConfigPath = "~/.ssh/beacon-personal.conf"

// ConnectionConfig returns a personal connection's SSH configuration and the channel's public host key.
func (g *Gate) ConnectionConfig(who Actor, address, machine string) (config, knownHosts string) {
	host, port, _ := net.SplitHostPort(address)
	p, ok := g.principal(who)
	if host == "" || !ok || !p.Person() || !p.Reaches(machine) {
		return "", ""
	}
	if _, ok := g.d.Store.Machine(machine); !ok {
		return "", ""
	}
	config = sshHostConfig("beacon-"+machine, machine, host, port)
	config += "\n  IdentityFile ~/.ssh/beacon-personal\n  IdentitiesOnly yes\n  ControlPath none"
	return config, "beacon " + g.HostKey()
}

// MachineInput adds a machine. Address is host or host:port (22 by default), or "connector" for a
// machine behind NAT that connects out to the channel itself; User defaults to beacon. Replace registers
// the machine again, pinning its host key again after it was reinstalled, say; like every other change
// of a machine it takes access to all machines (machine_writes.go). ConnectorKey is the public key a connector
// machine signs in with, and HostKey its sshd's host key, which Beacon otherwise learns the first time
// the machine connects; both are for connector machines only. Gateway names the machine Beacon reaches
// it through, for a machine in a network Beacon cannot reach (gateway.go): Address is then where the
// gateway connects to.
type MachineInput struct {
	Name         string `json:"name"`
	Address      string `json:"address"`
	Gateway      string `json:"gateway,omitempty"`
	User         string `json:"user,omitempty"`
	Critical     bool   `json:"critical,omitempty"`
	Note         string `json:"note,omitempty"`
	Replace      bool   `json:"replace,omitempty"`
	ConnectorKey string `json:"connector_key,omitempty"`
	HostKey      string `json:"host_key,omitempty"`
	// Protocol is ssh (none) or telnet, for a Telnet device: at its address (port 23 by default) or
	// through a gateway, with no host key and nothing to set up on it; its accounts are names for access
	// rules, each with the login Beacon keeps for it, if any (telnet_login.go). Like the address, it
	// changes only when the machine is added again with Replace, which forgets the logins kept.
	Protocol string `json:"protocol,omitempty"`
	// Accounts are the machine's accounts (the first the default, unless User names another); Platform
	// linux or other; Labels its labels; Groups the machine groups it sits in.
	Accounts []store.MachineAccount `json:"accounts,omitempty"`
	Platform string                 `json:"platform,omitempty"`
	Labels   map[string]string      `json:"labels,omitempty"`
	Groups   []string               `json:"groups,omitempty"`
	// Databases are the ports behind it that speak a database's protocol.
	Databases []store.MachineDatabase `json:"databases,omitempty"`

	quiet bool // a machine of an import, which tells the chat once for the whole file
}

// assets gives m the input's accounts, platform, labels and groups.
func (in MachineInput) assets(m *store.Machine) {
	m.Accounts, m.Platform, m.Labels, m.Groups, m.Databases = in.Accounts, in.Platform, in.Labels, in.Groups, in.Databases
}

// accountNames are the accounts a new machine is to have.
func (in MachineInput) accountNames() []string {
	m := store.Machine{User: in.User, Accounts: in.Accounts}
	return m.AccountNames()
}

// Added is a machine just added, with what it needs before agents can use it.
type Added struct {
	Machine MachineView `json:"machine"`
	// TrustedUserCAKey is the line for the machine's TrustedUserCAKeys file.
	TrustedUserCAKey string `json:"trusted_user_ca_key"`
	// Setup is what to run on the machine, as root, for a machine Beacon dials: the certificate
	// authority, trusted for the machine's accounts alone, and the accounts.
	Setup string `json:"setup,omitempty"`
	// Connector is the machine-side setup of a machine behind NAT; nil for a machine Beacon dials.
	Connector *ConnectorSetup `json:"connector,omitempty"`
}

// Add pins a machine's host key and adds it.
func (g *Gate) Add(ctx context.Context, who Actor, in MachineInput) (Added, error) {
	if g == nil {
		return Added{}, ErrDisabled
	}
	if !store.MachineName.MatchString(in.Name) {
		return Added{}, fmt.Errorf("%w: a machine's name is its host name: lower case letters, digits and dashes", ErrBadInput)
	}
	if in.User == "" && len(in.Accounts) > 0 {
		in.User = in.Accounts[0].Name
	}
	if in.User == "" {
		in.User = defaultUser
	}
	if !store.ValidMachineUser(in.User) {
		return Added{}, fmt.Errorf("%w: user %q is not an account name", ErrBadInput, in.User)
	}
	addr := strings.TrimSpace(in.Address)
	in.Gateway = strings.TrimSpace(in.Gateway)
	proto, err := store.NormalProtocol(in.Protocol)
	if err != nil {
		return Added{}, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	telnet := proto == store.ProtocolTelnet
	if addr == store.ConnectorAddress {
		switch {
		case telnet:
			return Added{}, fmt.Errorf("%w: a Telnet device is reached at its address, or through a gateway in its network; it runs no connector", ErrBadInput)
		case in.Gateway != "":
			return Added{}, fmt.Errorf("%w: a machine behind NAT connects out to Beacon itself and goes through no gateway", ErrBadInput)
		}
		return g.addConnector(ctx, who, in)
	}
	if in.ConnectorKey != "" || in.HostKey != "" {
		return Added{}, fmt.Errorf("%w: connector_key and host_key are for a machine behind NAT, added with the address %s; Beacon pins the host key of a machine it dials itself", ErrBadInput, store.ConnectorAddress)
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		port := "22"
		if telnet {
			port = "23"
		}
		addr = net.JoinHostPort(addr, port)
	}
	h, port, _ := net.SplitHostPort(addr)
	if n, err := strconv.Atoi(port); h == "" || err != nil || n < 1 || n > 65535 {
		return Added{}, fmt.Errorf("%w: address is a host name or address, optionally with :port (1 to 65535)", ErrBadInput)
	}
	old, exists := g.d.Store.Machine(in.Name)
	if err := g.mayRegister(who, in, old, exists); err != nil {
		return Added{}, err
	}
	var gw store.Machine
	if in.Gateway != "" {
		var err error
		if gw, err = g.checkGatewayInput(in.Name, in.Gateway); err != nil {
			return Added{}, err
		}
	}
	// Beacon's own host is protected where Beacon dials from it: at the machine's address, or at its
	// gateway's. Behind a gateway elsewhere, a local address is the gateway's own host.
	local := cli(who) || g.d.LocalMachines
	switch {
	case in.Gateway == "" && !local && LocalHost(h):
		return Added{}, errLocal(addr)
	case in.Gateway != "" && !local && localGateway(gw):
		return Added{}, errLocalGateway(gw)
	}
	if exists && !in.Replace {
		return Added{}, fmt.Errorf("%w (%s at %s); add it with replace to pin its host key again", ErrExists, old.Name, old.Address)
	}
	if why := g.d.Store.MachineAlias(store.Machine{Name: in.Name, Address: addr, Gateway: in.Gateway}); why != "" { // before Beacon dials it
		return Added{}, aliasError(why)
	}
	if telnet {
		return g.addTelnet(ctx, who, in, addr, old, exists)
	}
	var keys hostKeySet
	if in.Gateway != "" {
		keys, err = g.hostKeysVia(ctx, gw, store.Machine{Name: in.Name, Address: addr, User: in.User}, who, local)
		if err != nil && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrUnreachable) {
			err = fmt.Errorf("%w: %s through the gateway %s: %v", ErrUnreachable, addr, gw.Name, err) //nolint:errorlint // one wrapped error is enough
		}
	} else if keys, err = g.hostKeys(ctx, addr, local); err != nil && !errors.Is(err, ErrForbidden) {
		err = fmt.Errorf("%w: %s: %v", ErrUnreachable, addr, err) //nolint:errorlint // one wrapped error is enough
	}
	if err != nil {
		return Added{}, err
	}
	m := store.Machine{Name: in.Name, Address: addr, Gateway: in.Gateway, User: in.User, HostKey: keys.pinned(), HostKeys: keys.lines(),
		Critical: in.Critical, Note: strings.TrimSpace(in.Note), Added: g.now().UTC(), AddedBy: who.Name}
	in.assets(&m)
	route := addr
	if in.Gateway != "" {
		route += " through the gateway " + in.Gateway
	}
	defer g.endLinks(ctx, who)()
	m, err = g.registerMachine(who, m, old, exists, func(_, m store.Machine) []store.AuditEntry {
		return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_add", Target: m.Name, Detail: route + " " + keys.fingerprints()}}
	})
	if err != nil {
		return Added{}, err
	}
	if exists { // a connector it had, signed in to the old registration, ends, and what was open on the machine it replaces closes
		g.connectors.close(in.Name)
		g.Recheck()
	}
	if !in.quiet {
		if in.Gateway != "" {
			g.post(ctx, i18n.T(g.lang(), "%s added machine %s (%s through the gateway %s)", who.Name, m.Name, addr, in.Gateway))
		} else {
			g.post(ctx, i18n.T(g.lang(), "%s added machine %s (%s)", who.Name, m.Name, addr))
		}
	}
	t, _ := g.principal(who)
	return Added{Machine: g.view(m, t, g.linksFor(who, PlaceTelnet)), TrustedUserCAKey: g.CAPublicKey(), Setup: g.machineSetup(m)}, nil
}

// addTelnet adds the Telnet device in at addr, in place of old when it exists, once Add has checked what
// adding any machine takes. Beacon does not dial it: a Telnet device shows no host key to pin, and Check
// connection says whether it answers. It needs nothing on its side, and runs no setup.
func (g *Gate) addTelnet(ctx context.Context, who Actor, in MachineInput, addr string, old store.Machine, exists bool) (Added, error) {
	if in.Platform == "" {
		in.Platform = store.PlatformOther
	}
	m := store.Machine{Name: in.Name, Address: addr, Gateway: in.Gateway, Protocol: store.ProtocolTelnet, User: in.User,
		Critical: in.Critical, Note: strings.TrimSpace(in.Note), Added: g.now().UTC(), AddedBy: who.Name}
	in.assets(&m)
	route := addr + " over Telnet"
	if in.Gateway != "" {
		route += " through the gateway " + in.Gateway
	}
	defer g.endLinks(ctx, who)()
	m, err := g.registerMachine(who, m, old, exists, func(_, m store.Machine) []store.AuditEntry {
		return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_add", Target: m.Name, Detail: route}}
	})
	if err != nil {
		return Added{}, err
	}
	if exists { // what was open on the machine it replaces closes, and a connector it had ends
		g.connectors.close(in.Name)
		g.Recheck()
	}
	if !in.quiet {
		if in.Gateway != "" {
			g.post(ctx, i18n.T(g.lang(), "%s added Telnet device %s (%s through the gateway %s)", who.Name, m.Name, addr, in.Gateway))
		} else {
			g.post(ctx, i18n.T(g.lang(), "%s added Telnet device %s (%s)", who.Name, m.Name, addr))
		}
	}
	t, _ := g.principal(who)
	return Added{Machine: g.view(m, t, g.linksFor(who, PlaceTelnet))}, nil
}

// machineSetup is what a machine Beacon dials needs, as root: the certificate authority, trusted for
// the machine's accounts alone, and each account. A Telnet device needs nothing.
func (g *Gate) machineSetup(m store.Machine) string {
	if m.Telnet() {
		return ""
	}
	return asRoot(g.trustLines(m))
}

// MachineUpdate changes only the restorable metadata. A nil field keeps the current value.
type MachineUpdate = store.MachineMetadataUpdate

// registerMachine registers m, in place of old when it exists, with the audit entries record gives in
// the same transaction: without them, nothing is registered (store.ErrUnrecorded).
func (g *Gate) registerMachine(who Actor, m, old store.Machine, exists bool, record store.Record[store.Machine]) (store.Machine, error) {
	var previous *store.Machine
	if exists {
		previous = &old
	}
	m, err := g.d.Store.RegisterMachineRecorded(m, previous, who.Via, func(before, after store.Machine) error {
		before.Name = after.Name // a new machine's before is empty: what selects it by its name gives nothing new
		return g.mayMove(who, func(r store.Reach) error { return r.MovesMachine(before, after) })
	}, record)
	if errors.Is(err, store.ErrExists) && !exists {
		return m, fmt.Errorf("%w (%s)", ErrExists, m.Name)
	}
	return m, registrationError(m.Name, err)
}

var (
	ErrMachineChanged = errors.New("machine settings changed; reload the current version and try again")
	ErrMachineVersion = errors.New("no such version in this machine's current registration")
)

func machineVersionError(name string, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w called %q", ErrNoMachine, name)
	case errors.Is(err, store.ErrConflict):
		return ErrMachineChanged
	case errors.Is(err, store.ErrMachineVersion):
		return ErrMachineVersion
	case errors.Is(err, store.ErrMachineUser), errors.Is(err, store.ErrMachineAccounts), errors.Is(err, store.ErrMachineLabels),
		errors.Is(err, store.ErrMachineGroups), errors.Is(err, store.ErrMachinePlatform), errors.Is(err, store.ErrMachineDatabases),
		errors.Is(err, store.ErrMachineGateway), errors.Is(err, store.ErrMachineProtocol):
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	case errors.Is(err, store.ErrGatewayInUse):
		return fmt.Errorf("%w: %s", ErrGatewayInUse, strings.TrimPrefix(err.Error(), store.ErrGatewayInUse.Error()+": "))
	case errors.Is(err, store.ErrMachineAlias): // a gateway changed to one where another machine is at the address
		return aliasError(strings.TrimPrefix(err.Error(), store.ErrMachineAlias.Error()+": "))
	}
	return err
}

// Update patches machine metadata and records any resulting revision.
func (g *Gate) Update(ctx context.Context, who Actor, name string, in MachineUpdate) (MachineView, error) {
	if in.IfVersion != nil && *in.IfVersion < 0 {
		return MachineView{}, fmt.Errorf("%w: if_version must be non-negative", ErrBadInput)
	}
	return g.applyMachineMetadata(ctx, who, name, in, 0)
}

// MachineHistory returns the current registration's metadata versions, newest first.
func (g *Gate) MachineHistory(name string, before int64, limit int) (store.MachineHistory, error) {
	if g == nil {
		return store.MachineHistory{}, ErrDisabled
	}
	if limit == 0 {
		limit = 30
	}
	if limit < 0 || limit > 100 || before < 0 {
		return store.MachineHistory{}, fmt.Errorf("%w: limit must be between 1 and 100 and before non-negative", ErrBadInput)
	}
	out, err := g.d.Store.MachineMetadataHistory(name, before, limit)
	return out, machineVersionError(name, err)
}

type MachineRestore struct {
	Version   int64 `json:"version" jsonschema:"the earlier metadata version to restore"`
	IfVersion int64 `json:"if_version" jsonschema:"the current metadata version, as the machine's history gives it"`
}

// RestoreMachine copies an earlier snapshot into a fresh version without changing identity fields.
func (g *Gate) RestoreMachine(ctx context.Context, who Actor, name string, in MachineRestore) (MachineView, error) {
	if in.Version <= 0 || in.IfVersion <= in.Version {
		return MachineView{}, fmt.Errorf("%w: choose an older version and send the current version as if_version", ErrBadInput)
	}
	return g.applyMachineMetadata(ctx, who, name, MachineUpdate{IfVersion: &in.IfVersion}, in.Version)
}

// patchMachine changes a machine's settings as who may, recording its version and the audit entry; the
// caller closes what the change ends (Recheck) and tells the chat.
func (g *Gate) patchMachine(who Actor, name string, in MachineUpdate, restore int64) (before, after store.Machine, err error) {
	check := func(before, after store.Machine) error { return g.mayEdit(who, before, after) }
	before, after, err = g.d.Store.PatchMachineMetadata(name, in, restore, who.Name, who.Via, check, store.Cause{Run: who.Run, Reason: who.Reason})
	return before, after, machineVersionError(name, err)
}

func (g *Gate) applyMachineMetadata(ctx context.Context, who Actor, name string, in MachineUpdate, restore int64) (MachineView, error) {
	if g == nil {
		return MachineView{}, ErrDisabled
	}
	defer g.endLinks(ctx, who)()
	before, m, err := g.patchMachine(who, name, in, restore)
	if err != nil {
		return MachineView{}, err
	}
	if before.MetadataVersion != m.MetadataVersion {
		g.Recheck() // another account, the critical mark or another route: what was open by whoever no longer reaches it, or on the old route, closes
		switch {
		case restore > 0:
			g.post(ctx, i18n.T(g.lang(), "%s restored machine %s to settings from version %d", who.Name, m.Name, restore))
		case m.Gateway != before.Gateway && m.Gateway == "":
			g.post(ctx, i18n.T(g.lang(), "%s changed machine %s: %s, no gateway", who.Name, m.Name, m.Address))
		case m.Gateway != before.Gateway:
			g.post(ctx, i18n.T(g.lang(), "%s changed machine %s: %s through the gateway %s", who.Name, m.Name, m.Address, m.Gateway))
		default:
			g.post(ctx, i18n.T(g.lang(), "%s changed machine %s", who.Name, m.Name))
		}
	}
	t, _ := g.principal(who)
	return g.view(m, t, g.linksFor(who, PlaceTelnet)), nil
}

// Remove forgets a machine; its sessions stay on record. What is open on it closes, and a connector
// machine's connection too.
func (g *Gate) Remove(ctx context.Context, who Actor, name string) error {
	if g == nil {
		return ErrDisabled
	}
	return g.remove(ctx, who, name)
}

func (g *Gate) remove(ctx context.Context, who Actor, name string) error {
	if g == nil {
		return ErrDisabled
	}
	defer g.endLinks(ctx, who)()
	if err := g.forget(who, name); err != nil {
		return err
	}
	g.Recheck()
	g.post(ctx, i18n.T(g.lang(), "%s removed machine %s", who.Name, name))
	return nil
}

// forget removes a machine as who may, closes its connector's connection and records the removal; the
// caller closes what was open on it (Recheck) and tells the chat.
func (g *Gate) forget(who Actor, name string) error {
	check := func(m store.Machine) error { return g.mayChange(who, machineChange{critical: m.Critical}) }
	collector, _ := g.d.Store.MachineCollector(name) // its token goes with the machine
	if err := g.d.Store.DeleteMachineIf(name, check); err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrGatewayInUse) || errors.Is(err, store.ErrConflict) {
			return machineVersionError(name, err)
		}
		return err
	}
	g.connectors.close(name)
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_remove", Target: name})
	g.dropCollector(who, name, collector)
	return nil
}

// hostKeys asks the machine at addr for a host key of each kind (probeHostKeys).
func (g *Gate) hostKeys(ctx context.Context, addr string, local bool) (hostKeySet, error) {
	ctx, cancel := context.WithTimeout(ctx, hostKeysWait)
	defer cancel()
	return probeHostKeys(func() (net.Conn, error) {
		nc, err := g.d.Dial(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		if !local && ReachedLocal(nc) { // a name for this host's own address
			_ = nc.Close()
			return nil, errLocal(addr)
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = nc.SetDeadline(dl)
		}
		return nc, nil
	}, addr)
}
