package probe

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// A module's file fields (password_file, and every other *_file: tokens, client secrets, certificates,
// keys and CAs) name files on the probe's machine, and whoever holds config:write chooses their values.
// So that such a holder cannot have a probe read any file on its machine and send it as a credential,
// the values are file names in one directory, the secrets directory (beacon-probe -secrets-dir), never
// paths: the probe refuses anything else before reading (reason config), and the centre refuses it when
// a module is put or imported (config.invalid).

// DefaultSecretsDir is where a probe looks for the files its modules name.
const DefaultSecretsDir = "/etc/beacon-probe/secrets" //nolint:gosec // G101: a directory, not a credential

// SecretName checks the value of a module's file field: a file name to be found in the secrets
// directory, without a path. field names the field, for the error; an empty name is no file.
func SecretName(field, name string) error {
	switch {
	case name == "":
		return nil
	case strings.ContainsAny(name, `/\`), strings.Contains(name, ".."), filepath.IsAbs(name), name == ".",
		strings.ContainsFunc(name, unicode.IsControl):
		return fmt.Errorf("%s %q: put the file under the probe's secrets directory (%s by default; beacon-probe -secrets-dir) "+
			"and name it there without a path, such as %q", field, name, DefaultSecretsDir, "registry-password")
	}
	return nil
}

type secretFile struct{ field, name string }

// secretFiles lists the module's file fields: every *_file a module may carry. A new one goes here, and
// nowhere else, to be checked and read through the secrets directory.
func (m *Module) secretFiles() []secretFile {
	out := []secretFile{{"registry.password_file", m.Registry.PasswordFile}, {"git.password_file", m.Git.PasswordFile},
		{"http.bearer_token_file", m.HTTP.BearerTokenFile}, {"redis.password_file", m.Redis.PasswordFile},
		{"postgres.password_file", m.Postgres.PasswordFile}, {"mysql.password_file", m.MySQL.PasswordFile},
		{"mongodb.password_file", m.MongoDB.PasswordFile},
		{"mqtt.password_file", m.MQTT.PasswordFile}, {"rabbitmq.password_file", m.RabbitMQ.PasswordFile},
		{"kafka.password_file", m.Kafka.PasswordFile}, {"sqlserver.password_file", m.SQLServer.PasswordFile},
		{"snmp.community_file", m.SNMP.CommunityFile}, {"snmp.auth_password_file", m.SNMP.AuthPasswordFile},
		{"snmp.priv_password_file", m.SNMP.PrivPasswordFile}, {"radius.password_file", m.RADIUS.PasswordFile},
		{"radius.secret_file", m.RADIUS.SecretFile}}
	if m.HTTP.BasicAuth != nil {
		out = append(out, secretFile{"http.basic_auth.password_file", m.HTTP.BasicAuth.PasswordFile})
	}
	if m.HTTP.ProxyAuth != nil {
		out = append(out, secretFile{"http.proxy_auth.password_file", m.HTTP.ProxyAuth.PasswordFile})
	}
	if c := m.HTTP.TLSConfig; c != nil {
		out = append(out, secretFile{"http.tls_config.ca_file", c.CAFile}, secretFile{"http.tls_config.cert_file", c.CertFile},
			secretFile{"http.tls_config.key_file", c.KeyFile})
	}
	if o := m.HTTP.OAuth2; o != nil {
		out = append(out, secretFile{"http.oauth2.client_secret_file", o.ClientSecretFile})
	}
	if n := m.HTTP.NTLM; n != nil {
		out = append(out, secretFile{"http.ntlm.password_file", n.PasswordFile})
	}
	if c := m.Docker.TLSConfig; c != nil {
		out = append(out, secretFile{"docker.tls_config.ca_file", c.CAFile}, secretFile{"docker.tls_config.cert_file", c.CertFile},
			secretFile{"docker.tls_config.key_file", c.KeyFile})
	}
	return out
}

// CheckSecretFiles checks every module's file fields with SecretName. The centre refuses a module file
// that fails it. A probe still parses such a file (an older gateway may hand one out) and refuses each
// probe that would read the file, so that the other modules keep working.
func CheckSecretFiles(ms *Modules) error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(ms.Modules)) {
		m := ms.Modules[name]
		if m == nil {
			continue
		}
		for _, f := range m.secretFiles() {
			if err := SecretName(f.field, f.name); err != nil {
				errs = append(errs, fmt.Errorf("module %s: %w", name, err))
			}
		}
	}
	return errors.Join(errs...)
}

// secret reads the file a module's field names from the secrets directory, trimmed; an empty name is
// no secret. The probe never reads outside that directory for a module.
func (p *Prober) secret(field, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if err := SecretName(field, name); err != nil {
		return "", err
	}
	dir := p.SecretsDir
	if dir == "" {
		dir = DefaultSecretsDir
	}
	path := filepath.Join(dir, name)
	if filepath.Dir(path) != filepath.Clean(dir) {
		return "", fmt.Errorf("%s %q: not a file name in the secrets directory", field, name)
	}
	b, err := os.ReadFile(path) //nolint:gosec // a plain file name in the secrets directory, checked above
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	return strings.TrimSpace(string(b)), nil
}
