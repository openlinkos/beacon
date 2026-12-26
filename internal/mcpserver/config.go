package mcpserver

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Option changes what the server offers.
type Option func(*options)

type options struct {
	monitors        *monitors.Service
	vault           *vault.Service
	vaultConfigured bool
	metadata        func(*http.Request) string
	me              func(store.Principal) api.Me
	overview        overviewFunc
	api             *api.Server
	inputs          Inputs
}

// WithMe gives whoami the view GET /api/v1/me gives (api.Server.MeOf).
func WithMe(fn func(store.Principal) api.Me) Option { return func(o *options) { o.me = fn } }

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
