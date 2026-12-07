package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/store"
)

// Message is one email: plain text, and the same in HTML when HTML is set, as multipart/alternative.
// ID is the Message-ID without its angle brackets; none makes one up.
type Message struct {
	From    mail.Address
	To      []mail.Address
	Subject string
	Date    time.Time
	ID      string
	Text    string
	HTML    string
}

// ErrBadAddress means an address cannot be written in a message.
var ErrBadAddress = errors.New("not an email address")

// ParseAddress reads one address, such as alice@example.com, without a display name or anything that
// could break a header (store.CleanEmail).
func ParseAddress(s string) (string, error) {
	a, err := store.CleanEmail(s)
	if err != nil || a == "" {
		return "", ErrBadAddress
	}
	return a, nil
}

// oneLine keeps a header's text to one line.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' || unicode.IsControl(r) }), " ")
}

// EncodeWord writes text in a header, RFC 2047 encoded when it is not printable ASCII: a mail's, or an
// HTTP request's to a channel.
func EncodeWord(s string) string {
	for _, r := range s {
		if r > 126 || r < 32 {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}

// newMessageID makes a Message-ID at the sender's domain.
func newMessageID(from string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	domain := "beacon.invalid"
	if _, d, ok := strings.Cut(from, "@"); ok && d != "" {
		domain = d
	}
	return hex.EncodeToString(b[:]) + "@" + domain
}

// Bytes writes the message with its headers: From, To, Subject, Date, Message-ID and MIME-Version, each
// part quoted-printable in UTF-8.
func (m Message) Bytes() ([]byte, error) {
	if _, err := ParseAddress(m.From.Address); err != nil {
		return nil, err
	}
	if len(m.To) == 0 {
		return nil, ErrBadAddress
	}
	var to []string
	for _, a := range m.To {
		if _, err := ParseAddress(a.Address); err != nil {
			return nil, err
		}
		a.Name = oneLine(a.Name)
		to = append(to, a.String())
	}
	if m.Date.IsZero() {
		m.Date = time.Now()
	}
	if m.ID == "" {
		m.ID = newMessageID(m.From.Address)
	}
	from := m.From
	from.Name = oneLine(from.Name)
	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("From", from.String())
	header("To", strings.Join(to, ", "))
	header("Subject", EncodeWord(oneLine(m.Subject)))
	header("Date", m.Date.Format(time.RFC1123Z))
	header("Message-ID", "<"+oneLine(m.ID)+">")
	header("MIME-Version", "1.0")
	header("Auto-Submitted", "auto-generated")
	if m.HTML == "" {
		header("Content-Type", "text/plain; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		if err := writeQP(&b, m.Text); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	header("Content-Type", mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": mw.Boundary()}))
	b.WriteString("\r\n")
	for _, part := range []struct{ kind, text string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.kind + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		var p bytes.Buffer
		if err := writeQP(&p, part.text); err != nil {
			return nil, err
		}
		if _, err := w.Write(p.Bytes()); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	b.Write(body.Bytes())
	return b.Bytes(), nil
}

// writeQP writes text quoted-printable, its line breaks as CRLF, ending with one.
func writeQP(b *bytes.Buffer, text string) error {
	q := quotedprintable.NewWriter(b)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if _, err := q.Write([]byte(text)); err != nil {
		return err
	}
	return q.Close()
}
