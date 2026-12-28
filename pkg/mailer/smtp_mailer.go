package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidHeader is returned when a value used in a message header contains
// a line break, which would let it inject other headers (e.g. Bcc).
var ErrInvalidHeader = errors.New("mailer: header value must not contain CR or LF")

// ErrAuthNotSupported is returned when there is a username but the server
// does not offer AUTH: an empty username sends without authenticating.
var ErrAuthNotSupported = errors.New("mailer: the server does not support AUTH; leave the username empty to send without it")

// DefaultTimeout is how long a message may take, from the connection to the
// server to its answer to the message, when WithTimeout is not given.
const DefaultTimeout = 10 * time.Second

type smtpConfig struct {
	host      string
	port      int
	fromEmail string
	fromName  string
}

type SMTPMailer struct {
	// auth is nil when there is no username: the message is sent without
	// authenticating, as to a relay that trusts the network.
	auth    smtp.Auth
	cfg     smtpConfig
	timeout time.Duration
	// now returns the time used in the Date header; replaced in tests.
	now func() time.Time
}

// Option changes a setting of the SMTPMailer.
type Option func(*SMTPMailer)

// WithTimeout limits each message to d, from the connection to the server to
// its answer to the message. Zero or less leaves only the deadline of the
// context given to SendHTML.
func WithTimeout(d time.Duration) Option {
	return func(m *SMTPMailer) { m.timeout = d }
}

// NewSMTPMailer sends the messages through the server at host:port. It
// authenticates with username and password (AUTH PLAIN, which needs TLS
// except on localhost), and sends without authenticating when username is
// empty. It upgrades to TLS whenever the server offers STARTTLS.
func NewSMTPMailer(username, password, host, fromName, fromEmail string, port int, opts ...Option) *SMTPMailer {
	m := &SMTPMailer{
		cfg: smtpConfig{
			host:      host,
			port:      port,
			fromEmail: fromEmail,
			fromName:  fromName,
		},
		timeout: DefaultTimeout,
		now:     time.Now,
	}
	if username != "" {
		m.auth = smtp.PlainAuth("", username, password, host)
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// SendHTML sends the message, waiting no longer than the timeout or the
// deadline of ctx: when either ends, the connection is closed, so nothing is
// left running and the message is not sent later.
func (m *SMTPMailer) SendHTML(ctx context.Context, to, subject, htmlBody string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	msg, err := m.buildMessage(to, subject, htmlBody)
	if err != nil {
		return err
	}

	if m.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.timeout)
		defer cancel()
	}

	if err := m.send(ctx, to, msg); err != nil {
		// a command cut by the closed connection fails with a network error:
		// the end of ctx is the cause
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("mailer: sending: %w", ctxErr)
		}
		return err
	}
	return nil
}

// send delivers msg as smtp.SendMail does, on a connection that ctx closes.
func (m *SMTPMailer) send(ctx context.Context, to string, msg []byte) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(m.cfg.host, strconv.Itoa(m.cfg.port)))
	if err != nil {
		return err
	}
	// ends any command waiting on the server when ctx ends
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	client, err := smtp.NewClient(conn, m.cfg.host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()

	if err := client.Hello("localhost"); err != nil {
		return err
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(&tls.Config{ServerName: m.cfg.host}); err != nil {
			return err
		}
	}

	if m.auth != nil {
		if ok, _ := client.Extension("AUTH"); !ok {
			return ErrAuthNotSupported
		}
		if err := client.Auth(m.auth); err != nil {
			return err
		}
	}

	if err := client.Mail(m.cfg.fromEmail); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	// the server took the message: a failed QUIT does not undo it, and an
	// error would have the caller send it twice
	_ = client.Quit()
	return nil
}

// buildMessage assembles the headers and the HTML body of the message.
// Non-ASCII values in the sender name and the subject are encoded (RFC 2047),
// so accents are shown correctly by every mail client.
func (m *SMTPMailer) buildMessage(to, subject, htmlBody string) ([]byte, error) {
	for name, value := range map[string]string{
		"to":         to,
		"subject":    subject,
		"from name":  m.cfg.fromName,
		"from email": m.cfg.fromEmail,
	} {
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("%w: %s", ErrInvalidHeader, name)
		}
	}

	messageID, err := m.newMessageID()
	if err != nil {
		return nil, err
	}

	from := mail.Address{Name: m.cfg.fromName, Address: m.cfg.fromEmail}

	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\n", from.String())
	fmt.Fprintf(&msg, "To: %s\r\n", to)
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", subject))
	fmt.Fprintf(&msg, "Date: %s\r\n", m.now().Format(time.RFC1123Z))
	fmt.Fprintf(&msg, "Message-ID: %s\r\n", messageID)
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(htmlBody)

	return msg.Bytes(), nil
}

// newMessageID returns a unique Message-ID in the form <random@sender-domain>.
func (m *SMTPMailer) newMessageID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("mailer: generating message id: %w", err)
	}

	domain := "localhost"
	if at := strings.LastIndex(m.cfg.fromEmail, "@"); at >= 0 && at < len(m.cfg.fromEmail)-1 {
		domain = m.cfg.fromEmail[at+1:]
	}

	return fmt.Sprintf("<%s@%s>", hex.EncodeToString(b), domain), nil
}

func (m *SMTPMailer) RenderTemplate(tpl string, data any) (string, error) {
	t, err := template.New("email").Parse(tpl)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
