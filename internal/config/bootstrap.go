package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultDataDir is where Beacon stores its database, encryption key, socket and local recordings.
const DefaultDataDir = "/var/lib/beacon"

// Bootstrap holds the process-level startup parameters needed to open the database and network
// listeners before reading runtime settings from the database. All operational settings live in the
// database and are managed through the console, REST API and MCP.
type Bootstrap struct {
	DataDir         string
	Listen          string
	GatewayListen   string // "off" or "" turns off the gateway listener
	SSHListen       string // "off" or "" turns off the SSH listener
	StorageDriver   string // sqlite (default) or postgres
	StoragePath     string // sqlite path; defaults to <DataDir>/beacon.db
	PostgresDSNFile string // required when StorageDriver is postgres
	PostgresDSN     string
	HAEnabled       bool
	HAName          string
	HAID            string
	HARenew         time.Duration
	HAExpire        time.Duration

	// Seed values are applied once when initializing an empty database on first start.
	Seed Seed
}

// Seed holds optional initial values read from environment variables on the very first start. Of the
// addresses and the proxies, a later change of the variable counts too (environment.go).
type Seed struct {
	PublicURL               string
	VictoriaMetrics         string
	VictoriaMetricsUser     string
	VictoriaMetricsPassword string
	SSHPublicAddress        string
	SSHPort                 string // the SSH channel's, for its address when only the public URL is given; "" when it is off
	SSHHostKeyPEM           string
	SSHCAKeyPEM             string
	RulesToken              string
	TrustedProxies          []string
	Language                string
	Timezone                string
	// BuiltinProbe is BEACON_BUILTIN_PROBE: off for a deployment that runs probes of its own beside the
	// centre, as the reference and try deployments do; "" keeps a new install's default, on.
	BuiltinProbe string
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// ParseServeFlags parses process startup flags and environment variables for `beacon serve`.
func ParseServeFlags(args []string, stderr io.Writer) (Bootstrap, bool) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	b := Bootstrap{
		HARenew:  5 * time.Second,
		HAExpire: 15 * time.Second,
	}
	dataDir := fs.String("data-dir", envOr("BEACON_DATA_DIR", DefaultDataDir), "directory holding beacon.db, master.key and recordings")
	listen := fs.String("listen", envOr("BEACON_LISTEN", ":17001"), "HTTP listen address for console, REST API and MCP")
	gwListen := fs.String("gateway-listen", envOr("BEACON_GATEWAY_LISTEN", ":17006"), "HTTP listen address for the metrics gateway, or off")
	sshListen := fs.String("ssh-listen", envOr("BEACON_SSH_LISTEN", ":17002"), "TCP listen address for the SSH channel, or off")
	driver := fs.String("storage", envOr("BEACON_STORAGE_DRIVER", "sqlite"), "database driver: sqlite or postgres")
	dsnFile := fs.String("postgres-dsn-file", strings.TrimSpace(os.Getenv("BEACON_POSTGRES_DSN_FILE")), "file containing the PostgreSQL connection string")
	haEnabled := fs.Bool("ha", strings.EqualFold(strings.TrimSpace(os.Getenv("BEACON_HA")), "true") || strings.TrimSpace(os.Getenv("BEACON_HA")) == "1", "enable PostgreSQL primary/standby lease")
	haName := fs.String("ha-name", envOr("BEACON_HA_NAME", "beacon"), "PostgreSQL HA lease name")
	haID := fs.String("ha-id", strings.TrimSpace(os.Getenv("BEACON_HA_ID")), "PostgreSQL HA instance identifier")
	if err := fs.Parse(args); err != nil {
		return Bootstrap{}, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return Bootstrap{}, false
	}
	b.DataDir = *dataDir
	b.Listen = *listen
	b.GatewayListen = normalListen(*gwListen)
	b.SSHListen = normalListen(*sshListen)
	b.StorageDriver = strings.ToLower(strings.TrimSpace(*driver))
	b.PostgresDSNFile = strings.TrimSpace(*dsnFile)
	b.HAEnabled = *haEnabled
	b.HAName = strings.TrimSpace(*haName)
	b.HAID = strings.TrimSpace(*haID)
	b.Seed = readSeedFromEnv()
	if _, port, err := net.SplitHostPort(b.SSHListen); err == nil {
		b.Seed.SSHPort = port
	}
	if err := b.Validate(); err != nil {
		fmt.Fprintln(stderr, err)
		return Bootstrap{}, false
	}
	return b, true
}

// ParseStorageFlags parses database location flags for offline CLI checks (`beacon audit`, `beacon storage`).
func ParseStorageFlags(fs *flag.FlagSet) *Bootstrap {
	b := &Bootstrap{}
	fs.StringVar(&b.DataDir, "data-dir", envOr("BEACON_DATA_DIR", DefaultDataDir), "directory holding beacon.db")
	fs.StringVar(&b.StorageDriver, "storage", envOr("BEACON_STORAGE_DRIVER", "sqlite"), "database driver: sqlite or postgres")
	fs.StringVar(&b.PostgresDSNFile, "postgres-dsn-file", strings.TrimSpace(os.Getenv("BEACON_POSTGRES_DSN_FILE")), "file containing the PostgreSQL connection string")
	return b
}

// FinalizeStorage validates and resolves storage paths and DSN for CLI database commands.
func (b *Bootstrap) FinalizeStorage() error {
	b.StorageDriver = strings.ToLower(strings.TrimSpace(b.StorageDriver))
	if b.DataDir == "" {
		b.DataDir = DefaultDataDir
	}
	if b.StoragePath == "" {
		b.StoragePath = filepath.Join(b.DataDir, "beacon.db")
	}
	switch b.StorageDriver {
	case "sqlite", "":
		b.StorageDriver = "sqlite"
	case "postgres":
		if b.PostgresDSNFile != "" && b.PostgresDSN == "" {
			raw, err := os.ReadFile(b.PostgresDSNFile)
			if err != nil {
				return fmt.Errorf("postgres-dsn-file: %w", err)
			}
			b.PostgresDSN = strings.TrimSpace(string(raw))
			if b.PostgresDSN == "" {
				return errors.New("postgres-dsn-file is empty")
			}
		}
		if b.PostgresDSN == "" {
			return errors.New("-postgres-dsn-file is required with -storage postgres")
		}
	default:
		return fmt.Errorf("storage %q: must be sqlite or postgres", b.StorageDriver)
	}
	return nil
}

// Validate checks listeners, storage driver and HA requirements.
func (b *Bootstrap) Validate() error {
	if err := b.FinalizeStorage(); err != nil {
		return err
	}
	if _, _, err := net.SplitHostPort(b.Listen); err != nil {
		return fmt.Errorf("listen %q is not an address such as :17001", b.Listen)
	}
	if b.GatewayListen != "" {
		if _, _, err := net.SplitHostPort(b.GatewayListen); err != nil {
			return fmt.Errorf("gateway-listen %q is not an address such as :17006 or off", b.GatewayListen)
		}
	}
	if b.SSHListen != "" {
		if _, _, err := net.SplitHostPort(b.SSHListen); err != nil {
			return fmt.Errorf("ssh-listen %q is not an address such as :17002 or off", b.SSHListen)
		}
	}
	if b.HAEnabled {
		if b.StorageDriver != "postgres" {
			return errors.New("-ha requires -storage postgres: the lease lives in PostgreSQL")
		}
		if b.HAName == "" {
			b.HAName = "beacon"
		}
	}
	return nil
}

func normalListen(v string) string {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "off") || strings.EqualFold(v, "none") || strings.EqualFold(v, "false") {
		return ""
	}
	return v
}

func readEnvOrFile(envKey, fileEnvKey string, trim bool) string {
	if v := os.Getenv(envKey); strings.TrimSpace(v) != "" {
		if trim {
			return strings.TrimSpace(v)
		}
		return v
	}
	if p := strings.TrimSpace(os.Getenv(fileEnvKey)); p != "" {
		if raw, err := os.ReadFile(p); err == nil { //nolint:gosec // G304: operator-configured bootstrap secret path
			if trim {
				return strings.TrimSpace(string(raw))
			}
			return string(raw)
		}
	}
	return ""
}

func readSeedFromEnv() Seed {
	vmURL := strings.TrimSpace(os.Getenv("BEACON_VM_URL"))
	if vmURL == "" {
		vmURL = strings.TrimSpace(os.Getenv("BEACON_VICTORIAMETRICS_URL"))
	}
	var proxies []string
	for _, p := range strings.Split(os.Getenv("BEACON_TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	return Seed{
		PublicURL:               strings.TrimSpace(os.Getenv("BEACON_PUBLIC_URL")),
		VictoriaMetrics:         vmURL,
		VictoriaMetricsUser:     strings.TrimSpace(os.Getenv("BEACON_VM_USER")),
		VictoriaMetricsPassword: readEnvOrFile("BEACON_VM_PASSWORD", "BEACON_VM_PASSWORD_FILE", true),
		SSHPublicAddress:        strings.TrimSpace(os.Getenv("BEACON_SSH_PUBLIC_ADDRESS")),
		SSHHostKeyPEM:           readEnvOrFile("BEACON_SSH_HOST_KEY", "BEACON_SSH_HOST_KEY_FILE", false),
		SSHCAKeyPEM:             readEnvOrFile("BEACON_SSH_CA_KEY", "BEACON_SSH_CA_KEY_FILE", false),
		RulesToken:              readEnvOrFile("BEACON_RULES_TOKEN", "BEACON_RULES_TOKEN_FILE", true),
		TrustedProxies:          proxies,
		Language:                strings.TrimSpace(os.Getenv("BEACON_LANGUAGE")),
		Timezone:                strings.TrimSpace(os.Getenv("BEACON_TIMEZONE")),
		BuiltinProbe:            strings.ToLower(strings.TrimSpace(os.Getenv("BEACON_BUILTIN_PROBE"))),
	}
}
