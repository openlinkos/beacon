package probe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strings"
)

// ---- smtp

// SMTP: the greeting (220), EHLO, and with STARTTLS an upgraded connection and EHLO again; then QUIT.
// Any 2xx answer to EHLO is up. Nothing is sent, and the probe never signs in.

func (p *Prober) smtp(ctx context.Context, m SMTPModule, target string) Result {
	port := "25"
	if m.TLS {
		port = "465"
	}
	addr := withPort(target, port)
	return p.serviceRun(ctx, m.IPConfig, m.ServiceTLS, addr, port, func(conn net.Conn, r *Result) error {
		tp := smtpReader(conn)
		if _, _, err := tp.ReadResponse(220); err != nil {
			return smtpError("the greeting", err)
		}
		ext, err := smtpEHLO(conn, tp)
		if err != nil || !m.StartTLS {
			if err == nil {
				_, _ = io.WriteString(conn, "QUIT\r\n")
			}
			return err
		}
		if !ext["STARTTLS"] {
			return &stepError{ReasonTLS, errors.New("the server does not offer STARTTLS")}
		}
		if _, err := io.WriteString(conn, "STARTTLS\r\n"); err != nil {
			return err
		}
		if _, _, err := tp.ReadResponse(220); err != nil {
			if te := (*textproto.Error)(nil); errors.As(err, &te) {
				return &stepError{ReasonTLS, err}
			}
			return smtpError("STARTTLS", err)
		}
		tc, err := p.startTLS(ctx, conn, addr, m.TLSConfig, r)
		if err != nil {
			return err
		}
		if _, err := smtpEHLO(tc, smtpReader(tc)); err != nil {
			return err
		}
		_, _ = io.WriteString(tc, "QUIT\r\n")
		return nil
	})
}

// smtpReader reads the server's answers, at most so much in all, so that a server cannot make the
// probe hold more.
func smtpReader(conn net.Conn) *textproto.Reader {
	return textproto.NewReader(bufio.NewReader(io.LimitReader(conn, maxServiceMessage)))
}

// smtpEHLO says EHLO and returns the extensions the server offers.
func smtpEHLO(conn net.Conn, tp *textproto.Reader) (map[string]bool, error) {
	if _, err := io.WriteString(conn, "EHLO localhost\r\n"); err != nil {
		return nil, err
	}
	_, msg, err := tp.ReadResponse(2)
	if err != nil {
		return nil, smtpError("EHLO", err)
	}
	ext := map[string]bool{}
	for _, line := range strings.Split(msg, "\n")[1:] {
		if f := strings.Fields(line); len(f) > 0 {
			ext[strings.ToUpper(f[0])] = true
		}
	}
	return ext, nil
}

// smtpError is banner for an unexpected answer, protocol for something that is not SMTP.
func smtpError(step string, err error) error {
	var te *textproto.Error
	var pe textproto.ProtocolError
	switch {
	case errors.As(err, &te):
		return answerError("%s: %d %s", step, te.Code, te.Msg)
	case errors.As(err, &pe):
		return protocolError("%s: %v", step, err)
	}
	return err
}
