package sshgate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAnsibleInventory: the inventory lists the machines the caller may open a session on, Telnet
// devices left out, at the channel's public address, each signed in as its name (or account@name),
// grouped by machine groups as nested as they are and by labels, with what Ansible needs to reach them
// through the channel; Ansible reads it as YAML.
func TestAnsibleInventory(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	if _, err := e.g.AnsibleInventory(nil, ""); !errors.Is(err, ErrNoPublicAddress) {
		t.Fatalf("without the channel's public address: %v", err)
	}
	e.g.d.PublicAddress = "ssh.example.com:17002"
	for _, g := range []store.MachineGroup{{Name: "Production"}, {Name: "Databases", Parent: "production"}, {Name: "Empty"}} {
		if _, err := e.st.SaveMachineGroup(g, "test", "cli"); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []store.Machine{
		{Name: "web-1", Address: "192.0.2.10:22", User: "beacon", Accounts: []store.MachineAccount{{Name: "beacon"}, {Name: "deploy"}},
			Groups: []string{"production"}, Labels: map[string]string{"role": "web", "env": "prod"}},
		{Name: "db-1", Address: "192.0.2.11:22", User: "beacon", Groups: []string{"databases"}, Labels: map[string]string{"env": "prod"}, Critical: true},
		{Name: "switch-1", Address: "192.0.2.2:23", User: "admin", Protocol: store.ProtocolTelnet, Groups: []string{"production"}},
	} {
		if err := e.st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	l, err := e.g.List(who, "")
	if err != nil {
		t.Fatal(err)
	}
	views := append(l.Machines, MachineView{Name: "elsewhere", Reachable: false, Protocol: store.ProtocolSSH})
	text, err := e.g.AnsibleInventory(views, "")
	if err != nil {
		t.Fatal(err)
	}
	var inv struct {
		All struct {
			Vars  map[string]any `yaml:"vars"`
			Hosts map[string]struct {
				User     string   `yaml:"ansible_user"`
				Accounts []string `yaml:"beacon_accounts"`
				Critical bool     `yaml:"beacon_critical"`
			} `yaml:"hosts"`
			Children map[string]struct {
				Hosts    map[string]any `yaml:"hosts"`
				Children map[string]struct {
					Hosts map[string]any `yaml:"hosts"`
				} `yaml:"children"`
			} `yaml:"children"`
		} `yaml:"all"`
	}
	if err := yaml.Unmarshal([]byte(text), &inv); err != nil {
		t.Fatalf("not YAML: %v\n%s", err, text)
	}
	v := inv.All.Vars
	if v["ansible_host"] != "ssh.example.com" || v["ansible_port"] != 17002 || v["ansible_remote_tmp"] != AnsibleRemoteTmp ||
		!strings.Contains(v["ansible_ssh_common_args"].(string), "HostKeyAlias=beacon") || !strings.Contains(v["ansible_ssh_common_args"].(string), "SendEnv=") {
		t.Errorf("the connection: %v", v)
	}
	if !strings.Contains(text, "#   beacon "+e.g.HostKey()) {
		t.Errorf("the host key to trust:\n%s", text)
	}
	if len(inv.All.Hosts) != 3 {
		t.Fatalf("hosts: %v\n%s", inv.All.Hosts, text)
	}
	if h := inv.All.Hosts["web-1"]; h.User != "web-1" || strings.Join(h.Accounts, ",") != "beacon,deploy" || h.Critical {
		t.Errorf("web-1: %+v", h)
	}
	if h := inv.All.Hosts["db-1"]; h.User != "db-1" || !h.Critical {
		t.Errorf("db-1: %+v", h)
	}
	if _, ok := inv.All.Hosts["switch-1"]; ok {
		t.Error("a Telnet device, which has no files for Ansible's modules")
	}
	prod := inv.All.Children["production"]
	if _, ok := prod.Hosts["web-1"]; !ok || len(prod.Hosts) != 1 {
		t.Errorf("production: %+v", prod)
	}
	if _, ok := prod.Children["databases"].Hosts["db-1"]; !ok {
		t.Errorf("databases, under production: %+v", prod.Children)
	}
	if _, ok := inv.All.Children["empty"]; ok {
		t.Error("a group with nobody's machines in it")
	}
	if g := inv.All.Children["label_env_prod"]; len(g.Hosts) != 2 {
		t.Errorf("label_env_prod: %+v", g)
	}
	if g := inv.All.Children["label_role_web"]; len(g.Hosts) != 1 {
		t.Errorf("label_role_web: %+v", g)
	}

	text, err = e.g.AnsibleInventory(views, "deploy")
	if err != nil || !strings.Contains(text, "ansible_user: deploy@web-1") || strings.Contains(text, "db-1") {
		t.Fatalf("as deploy, on the machines that have it: %v\n%s", err, text)
	}
	if ansibleName("2nd-floor.racks") != "_2nd_floor_racks" || ansibleName("label_env_prod-eu") != "label_env_prod_eu" {
		t.Error("group names Ansible takes")
	}
}

// TestAnsiblePlaybook runs Ansible itself through the channel, when ansible-playbook and ssh are on this
// machine, with python3 and an sftp-server for the test machine (which runs what it is asked with sh,
// here): a play of ping, command, copy and template from Beacon's inventory, pipelined on one
// ControlMaster connection and named by BEACON_RUN. Every task succeeds, and the run's sessions,
// commands and files are on record.
func TestAnsiblePlaybook(t *testing.T) {
	t.Parallel()
	needShell(t)
	playbook, err := exec.LookPath("ansible-playbook")
	if err != nil {
		t.Skip("no ansible-playbook here")
	}
	python, err := exec.LookPath("python3")
	_, serr := exec.LookPath("ssh")
	server := sftpServer()
	if err != nil || serr != nil || server == "" {
		t.Skip("Ansible needs ssh here, and python3 and an sftp-server for the test machine")
	}
	e := setup(t)
	e.tg.mu.Lock()
	e.tg.sftp = server
	e.tg.mu.Unlock()
	e.g.d.PublicAddress = e.addr
	dir := t.TempDir()
	cp, err := os.MkdirTemp("/tmp", "bcp") // a control socket's path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cp) })
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	e.giveKey(t, "claude-code", k)
	l, err := e.g.List(Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, "")
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := e.g.AnsibleInventory(l.Machines, "")
	if err != nil {
		t.Fatal(err)
	}
	home := e.tg.home
	files := map[string]string{
		"id_ed25519":  string(pem.EncodeToMemory(block)),
		"known_hosts": "beacon " + e.g.HostKey() + "\n",
		"beacon.yml":  inventory,
		"motd.j2":     "machine {{ inventory_hostname }}\n",
		"site.yml": "- hosts: all\n  gather_facts: false\n  tasks:\n    - ansible.builtin.ping:\n    - ansible.builtin.command: echo hello\n" +
			"    - ansible.builtin.copy: {content: \"copied\\n\", dest: \"" + home + "/copied.txt\"}\n" +
			"    - ansible.builtin.template: {src: motd.j2, dest: \"" + home + "/motd\"}\n",
		"ansible.cfg": "[defaults]\ninventory = beacon.yml\nprivate_key_file = " + filepath.Join(dir, "id_ed25519") + "\ninterpreter_python = " + python +
			"\n\n[ssh_connection]\npipelining = True\ncontrol_path_dir = " + cp +
			"\nssh_extra_args = -F /dev/null -o UserKnownHostsFile=" + filepath.Join(dir, "known_hosts") + " -o IdentitiesOnly=yes\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(playbook, "site.yml")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ANSIBLE_CONFIG="+filepath.Join(dir, "ansible.cfg"), "ANSIBLE_HOME="+filepath.Join(dir, "home"),
		"ANSIBLE_LOCAL_TEMP="+filepath.Join(dir, "tmp"), "ANSIBLE_NOCOLOR=1", store.RunEnv+"=ansible-test", store.ReasonEnv+"=try a play")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "failed=0") || !strings.Contains(string(out), "unreachable=0") {
		t.Fatalf("ansible-playbook: %v\n%s", err, out)
	}
	for name, want := range map[string]string{"copied.txt": "copied\n", "motd": "machine box\n"} {
		if b, err := os.ReadFile(filepath.Join(home, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(home, "~*")); len(left) > 0 {
		t.Errorf("Ansible left %v in the account's home", left)
	}
	// The master connection stays a minute (ControlPersist): end it, so that its sessions are on record.
	if socks, _ := filepath.Glob(filepath.Join(cp, "*")); len(socks) > 0 {
		_ = exec.Command("ssh", "-F", "/dev/null", "-o", "ControlPath="+socks[0], "-O", "exit", "box").Run()
	}
	var recs []store.SessionRecord
	for deadline := time.Now().Add(testWait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		recs = e.st.Sessions(200, func(r store.SessionRecord) bool { return r.Run == "ansible-test" && !r.Ended.IsZero() })
		if len(recs) >= 6 {
			break
		}
	}
	kinds := map[string]int{}
	for _, r := range recs {
		kinds[r.Kind]++
		if r.Exit == nil || *r.Exit != 0 || r.Reason != "try a play" {
			t.Errorf("a session of the run: %s %q exit %v reason %q", r.Kind, r.Command, r.Exit, r.Reason)
		}
	}
	if kinds["exec"] < 4 || kinds["sftp"] < 2 {
		t.Errorf("the run's sessions: %v", kinds)
	}
	if got, _, err := e.st.TransferRecords(store.RecordFilter{Run: "ansible-test", Limit: 50}); err != nil || len(got) < 2 {
		t.Errorf("the run's files: %d %v", len(got), err)
	}
}
