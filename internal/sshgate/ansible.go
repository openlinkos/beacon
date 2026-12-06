package sshgate

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/store"
)

// An Ansible inventory of the machines a caller reaches, for its own ansible and ansible-playbook
// through the channel: Beacon runs no playbooks of its own. Ansible's ssh connection signs in to the
// channel as each machine (or account@machine), multiplexes its sessions on one connection
// (ControlMaster), copies modules over SFTP and runs them with python3, or pipes them in (pipelining);
// every one of those is a session on record, each command a command record and each file a transfer,
// tied to the run BEACON_RUN names (SendEnv). Written as YAML, which Ansible's yaml inventory plugin,
// on by default, reads.

// ErrNoPublicAddress is an inventory asked for while the channel's public address is not set: it is
// where Ansible connects.
var ErrNoPublicAddress = errors.New("the SSH channel's public address is not set (Settings › SSH channel, ssh.public_address), and the inventory needs it")

// AnsibleRemoteTmp is where Ansible keeps its temporary files on a machine: in the account's own home,
// as by default. Ansible expands its default, ~/.ansible/tmp, as ~ANSIBLE_USER, and ansible_user here
// names the machine (web-1, deploy@web-1), no account on it: the shell leaves the word as it is, and
// Ansible makes a directory called ~web-1 in the home.
const AnsibleRemoteTmp = "$HOME/.ansible/tmp"

// ansibleGroup is a group of the YAML inventory, its fields in the order Ansible's documentation writes
// them.
type ansibleGroup struct {
	Vars     map[string]any           `yaml:"vars,omitempty"`
	Hosts    map[string]any           `yaml:"hosts,omitempty"`
	Children map[string]*ansibleGroup `yaml:"children,omitempty"`
}

// ansibleHost is a host's variables: how it is reached through the channel, and what Beacon says of it.
type ansibleHost struct {
	User     string   `yaml:"ansible_user"`
	Accounts []string `yaml:"beacon_accounts,flow"`
	Critical bool     `yaml:"beacon_critical,omitempty"`
}

// ansibleName is s as an Ansible group name: letters, digits and underscores, not starting with a digit.
func ansibleName(s string) string {
	b := []byte(s)
	for i, c := range b {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			b[i] = '_'
		}
	}
	if len(b) == 0 || b[0] >= '0' && b[0] <= '9' {
		return "_" + string(b)
	}
	return string(b)
}

// AnsibleInventory writes an Ansible inventory of machines, as List gave them to the caller: those it may
// open a session on, Telnet devices left out, at the channel's public address. ansible_user is the
// machine's name, which signs in as the default account the caller's rules allow, or account@machine
// with account, when machines are those the caller may use as it. Hosts sit in groups named after their
// machine groups, nested as the groups are, and after their labels (label_KEY_VALUE); beacon_accounts are
// the accounts the caller may use there, and beacon_critical marks a core machine.
func (g *Gate) AnsibleInventory(machines []MachineView, account string) (string, error) {
	if g == nil {
		return "", ErrDisabled
	}
	host, port, err := net.SplitHostPort(g.PublicAddress())
	if err != nil || host == "" {
		return "", ErrNoPublicAddress
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", ErrNoPublicAddress
	}
	all := &ansibleGroup{
		Vars: map[string]any{"ansible_host": host, "ansible_port": n, "ansible_remote_tmp": AnsibleRemoteTmp,
			"ansible_ssh_common_args": `-o HostKeyAlias=beacon -o SendEnv="BEACON_RUN BEACON_REASON"`},
		Hosts: map[string]any{}, Children: map[string]*ansibleGroup{}}
	in := map[string][]string{} // machine group ID: the hosts in it
	for _, v := range machines {
		if !v.Reachable || v.Protocol == store.ProtocolTelnet {
			continue
		}
		var accounts []string
		for _, a := range v.Access {
			accounts = append(accounts, a.Account)
		}
		user := v.Name
		if account != "" {
			if !slices.Contains(accounts, account) {
				continue
			}
			user = account + "@" + v.Name
		}
		all.Hosts[v.Name] = ansibleHost{User: user, Accounts: accounts, Critical: v.Critical}
		for _, id := range v.Groups {
			in[id] = append(in[id], v.Name)
		}
		for k, val := range v.Labels {
			name := ansibleName("label_" + k + "_" + val)
			if all.Children[name] == nil {
				all.Children[name] = &ansibleGroup{Hosts: map[string]any{}}
			}
			all.Children[name].Hosts[v.Name] = struct{}{}
		}
	}
	// The machine groups, as a tree: a group with hosts in it or under it, under its parent.
	groups := g.MachineGroups()
	parent := map[string]string{}
	for _, mg := range groups {
		parent[mg.ID] = mg.Parent
	}
	nodes := map[string]*ansibleGroup{}
	var node func(id string) *ansibleGroup
	node = func(id string) *ansibleGroup {
		if n, ok := nodes[id]; ok {
			return n
		}
		n := &ansibleGroup{}
		nodes[id] = n
		p, ok := parent[id]
		switch {
		case ok && p != "" && p != id:
			up := node(p)
			if up.Children == nil {
				up.Children = map[string]*ansibleGroup{}
			}
			up.Children[ansibleName(id)] = n
		default:
			all.Children[ansibleName(id)] = n
		}
		return n
	}
	for id, hosts := range in {
		if _, known := parent[id]; !known {
			continue
		}
		n := node(id)
		if n.Hosts == nil {
			n.Hosts = map[string]any{}
		}
		for _, h := range hosts {
			n.Hosts[h] = struct{}{}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Ansible inventory from Beacon: the machines you reach, through its SSH channel at %s.\n", net.JoinHostPort(host, port))
	b.WriteString("# Each task is a recorded session; BEACON_RUN and BEACON_REASON in ansible-playbook's environment name the run.\n")
	b.WriteString("# Trust the channel's host key once, in ~/.ssh/known_hosts:\n")
	fmt.Fprintf(&b, "#   beacon %s\n", g.HostKey())
	b.WriteString("# ansible_remote_tmp keeps Ansible's temporary files in the account's own home: ansible_user names the\n")
	b.WriteString("# machine, not an account on it.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(map[string]*ansibleGroup{"all": all}); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}
