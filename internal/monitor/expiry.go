package monitor

import (
	"slices"
	"strings"
)

// How many days ahead a new monitor warns, unless it says otherwise: of its certificate, and of its domain.
const (
	DefaultCertDays   = 14
	DefaultDomainDays = 30
)

// WarnDays is how many days before its certificate (for RDAP, its domain) expires the monitor warns; 0: it does
// not. One that does not say warns of a domain, which is all it checks, but not of a certificate.
func (m *Monitor) WarnDays() int {
	switch {
	case m.CertExpiryDays != nil:
		return *m.CertExpiryDays
	case m.Type == TypeRDAP:
		return DefaultDomainDays
	}
	return 0
}

// WarnByDefault has a new monitor that does not say when to warn do so, where its checks see an expiry.
// dockerTLS says whether the Docker host it names speaks TLS. The console's form does the same (expiry-warning.ts).
func (m *Monitor) WarnByDefault(dockerTLS bool) {
	days := DefaultCertDays
	if m.Type == TypeRDAP {
		days = DefaultDomainDays
	} else if !m.seesCertificate(dockerTLS) {
		return
	}
	if m.CertExpiryDays == nil {
		m.CertExpiryDays = &days
	}
}

// seesCertificate says whether the monitor's checks speak TLS, and so read a certificate's expiry.
func (m *Monitor) seesCertificate(dockerTLS bool) bool {
	https := func(url string) bool { return strings.HasPrefix(strings.ToLower(url), "https://") }
	sql := func(s *SQL) bool { return s != nil && s.TLS }
	switch m.Type {
	case TypeHTTP, TypeRegistry, TypeGit:
		return https(m.Target)
	case TypeRabbitMQ:
		return https(m.Target) || m.RabbitMQ != nil && slices.ContainsFunc(m.RabbitMQ.Nodes, https)
	case TypeTCP:
		return m.TCP != nil && m.TCP.TLS
	case TypeGRPC:
		return m.GRPC == nil || !m.GRPC.Plaintext
	case TypeSMTP:
		return m.SMTP != nil && (m.SMTP.TLS || m.SMTP.StartTLS)
	case TypePostgres:
		return sql(m.Postgres)
	case TypeMySQL:
		return sql(m.MySQL)
	case TypeSQLServer:
		return sql(m.SQLServer)
	case TypeMongoDB:
		return m.MongoDB != nil && m.MongoDB.TLS
	case TypeRedis:
		return m.Redis != nil && m.Redis.TLS
	case TypeMQTT:
		return m.MQTT != nil && m.MQTT.TLS
	case TypeKafka:
		return m.Kafka != nil && m.Kafka.TLS
	case TypeDocker:
		return dockerTLS
	}
	return false
}
