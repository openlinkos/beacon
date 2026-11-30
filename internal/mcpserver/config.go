package mcpserver

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/secrets"
)

// Option changes what the server offers.
type Option func(*options)

type options struct {
	monitors              *monitors.Service
	settings              *config.Manager
	credentials           *secrets.Service
	credentialsConfigured bool
	metadata              func(*http.Request) string
}

// WithResourceMetadata names, for a request, the protected resource metadata (RFC 9728) that a 401
// points to, so that an MCP client can find where to sign in (package oauth).
func WithResourceMetadata(url func(*http.Request) string) Option {
	return func(o *options) { o.metadata = url }
}

// object is the output schema of tools whose results hold items a schema inferred from the Go types
// would not describe.
var object = map[string]any{"type": "object"}

// WithMonitors adds the monitor tools, which read and change the monitors Beacon holds.
func WithMonitors(m *monitors.Service) Option { return func(o *options) { o.monitors = m } }
