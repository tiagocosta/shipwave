package mailer

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

// fakeSMTPServer is a minimal SMTP server that accepts one message per
// connection and records what the client sent.
type fakeSMTPServer struct {
	listener net.Listener

	mu sync.Mutex
	// greetingDelay delays the 220 greeting, to simulate a slow server.
	greetingDelay time.Duration
	// rejectRcpt makes the server refuse the recipient.
	rejectRcpt bool
	// noAuth makes the server not offer AUTH, as a relay that trusts the network.
	noAuth bool
	// offerStartTLS makes the server offer STARTTLS, and refuse it when asked.
	offerStartTLS bool
	// dataDelay delays the answer to the message, to simulate a stalled server.
	dataDelay time.Duration
	// startTLSAsked tells whether the client asked for STARTTLS.
	startTLSAsked bool
	// rejectHello makes the server refuse EHLO and HELO.
	rejectHello bool
	// rejectData makes the server refuse the message after reading it.
	rejectData bool
	// dropOnQuit makes the server close the connection on QUIT, with no answer.
	dropOnQuit bool

	auth string // decoded AUTH PLAIN payload: "\x00user\x00password"
	from string
	rcpt []string
	data string
}

func newFakeSMTPServer() (*fakeSMTPServer, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &fakeSMTPServer{listener: l}
	go s.serve()
	return s, nil
}

func (s *fakeSMTPServer) port() int {
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *fakeSMTPServer) close() {
	_ = s.listener.Close()
}

func (s *fakeSMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTPServer) handle(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }

	s.mu.Lock()
	delay, rejectRcpt, noAuth, offerStartTLS, dataDelay := s.greetingDelay, s.rejectRcpt, s.noAuth, s.offerStartTLS, s.dataDelay
	rejectHello, rejectData, dropOnQuit := s.rejectHello, s.rejectData, s.dropOnQuit
	s.mu.Unlock()

	time.Sleep(delay)
	reply("220 localhost fake smtp")

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		verb := strings.ToUpper(strings.SplitN(cmd, " ", 2)[0])

		switch verb {
		case "EHLO", "HELO":
			if rejectHello {
				reply("554 5.7.1 no service for you")
				continue
			}
			// the first line names the server, the others are the extensions
			reply("250-localhost")
			if offerStartTLS {
				reply("250-STARTTLS")
			}
			if noAuth {
				reply("250 8BITMIME")
				continue
			}
			reply("250 AUTH PLAIN")
		case "STARTTLS":
			s.mu.Lock()
			s.startTLSAsked = true
			s.mu.Unlock()
			reply("454 4.7.0 TLS not available")
		case "AUTH":
			parts := strings.Fields(cmd) // AUTH PLAIN <base64>
			decoded, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			s.mu.Lock()
			s.auth = string(decoded)
			s.mu.Unlock()
			reply("235 2.7.0 authentication successful")
		case "MAIL":
			s.mu.Lock()
			s.from = extractAddress(cmd)
			s.mu.Unlock()
			reply("250 OK")
		case "RCPT":
			if rejectRcpt {
				reply("550 5.1.1 mailbox unavailable")
				continue
			}
			s.mu.Lock()
			s.rcpt = append(s.rcpt, extractAddress(cmd))
			s.mu.Unlock()
			reply("250 OK")
		case "DATA":
			reply("354 end data with <CR><LF>.<CR><LF>")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			time.Sleep(dataDelay)
			if rejectData {
				reply("554 5.6.0 message rejected")
				continue
			}
			s.mu.Lock()
			s.data = b.String()
			s.mu.Unlock()
			reply("250 OK queued")
		case "QUIT":
			if dropOnQuit {
				return
			}
			reply("221 bye")
			return
		default:
			reply("250 OK")
		}
	}
}

// extractAddress returns the address between < and > in "MAIL FROM:<a@b>".
func extractAddress(cmd string) string {
	start, end := strings.Index(cmd, "<"), strings.Index(cmd, ">")
	if start < 0 || end < start {
		return ""
	}
	return cmd[start+1 : end]
}

type smtpMailerTestSuite struct {
	suite.Suite
	server *fakeSMTPServer
	mailer *SMTPMailer
}

func TestSMTPMailerTestSuite(t *testing.T) {
	suite.Run(t, new(smtpMailerTestSuite))
}

// SetupTest starts a fresh fake SMTP server and a mailer pointing to it.
func (suite *smtpMailerTestSuite) SetupTest() {
	server, err := newFakeSMTPServer()
	suite.Require().NoError(err)
	suite.server = server
	suite.mailer = NewSMTPMailer("user", "secret", "127.0.0.1", "My App", "noreply@myapp.com", server.port())
}

func (suite *smtpMailerTestSuite) TearDownTest() {
	suite.server.close()
}

func (suite *smtpMailerTestSuite) send(ctx context.Context) error {
	return suite.mailer.SendHTML(ctx, "john@example.com", "Welcome", "<h1>Hello, John</h1>")
}

// receivedMessage parses the message received by the fake server, as a mail client would.
func (suite *smtpMailerTestSuite) receivedMessage() (*mail.Message, string) {
	suite.server.mu.Lock()
	data := suite.server.data
	suite.server.mu.Unlock()

	msg, err := mail.ReadMessage(strings.NewReader(data))
	suite.Require().NoError(err, "message must be a valid RFC 5322 message")
	body, err := io.ReadAll(msg.Body)
	suite.Require().NoError(err)
	return msg, string(body)
}

func (suite *smtpMailerTestSuite) assertNothingSent() {
	suite.server.mu.Lock()
	defer suite.server.mu.Unlock()
	suite.Empty(suite.server.data, "no message is sent")
}

func (suite *smtpMailerTestSuite) decodeHeader(value string) string {
	decoded, err := new(mime.WordDecoder).DecodeHeader(value)
	suite.Require().NoError(err)
	return decoded
}

func (suite *smtpMailerTestSuite) TestNewSMTPMailer() {
	suite.Equal("127.0.0.1", suite.mailer.cfg.host)
	suite.Equal(suite.server.port(), suite.mailer.cfg.port)
	suite.Equal("My App", suite.mailer.cfg.fromName)
	suite.Equal("noreply@myapp.com", suite.mailer.cfg.fromEmail)
	suite.NotNil(suite.mailer.auth)
	suite.Equal(DefaultTimeout, suite.mailer.timeout)
	suite.Equal(10*time.Second, DefaultTimeout)
	suite.NotNil(suite.mailer.now)
}

func (suite *smtpMailerTestSuite) Test_GivenNoTimeout_WhenSendHTML_ThenItIsSent() {
	suite.mailer.timeout = 0

	suite.Require().NoError(suite.send(context.Background()))

	_, body := suite.receivedMessage()
	suite.Equal("<h1>Hello, John</h1>\r\n", body)
}

func (suite *smtpMailerTestSuite) Test_GivenAServerRefusingTheGreeting_WhenSendHTML_ThenItFailsWithItsAnswer() {
	suite.setServer(func(s *fakeSMTPServer) { s.rejectHello = true })

	err := suite.send(context.Background())

	suite.Require().Error(err)
	suite.Contains(err.Error(), "554", "the answer of the server, not ErrAuthNotSupported")
	suite.NotErrorIs(err, ErrAuthNotSupported)
}

func (suite *smtpMailerTestSuite) Test_GivenAServerRefusingTheMessage_WhenSendHTML_ThenItFails() {
	suite.setServer(func(s *fakeSMTPServer) { s.rejectData = true })

	err := suite.send(context.Background())

	suite.Require().Error(err)
	suite.Contains(err.Error(), "554")
}

func (suite *smtpMailerTestSuite) Test_GivenAServerDroppingTheConnectionOnQuit_WhenSendHTML_ThenTheTakenMessageIsSent() {
	suite.setServer(func(s *fakeSMTPServer) { s.dropOnQuit = true })

	suite.Require().NoError(suite.send(context.Background()), "the server took the message")

	_, body := suite.receivedMessage()
	suite.Equal("<h1>Hello, John</h1>\r\n", body)
}

func (suite *smtpMailerTestSuite) Test_GivenWithTimeout_WhenNewSMTPMailer_ThenItIsTheTimeout() {
	for _, d := range []time.Duration{time.Second, 0} {
		m := NewSMTPMailer("user", "secret", "127.0.0.1", "My App", "noreply@myapp.com", 25, WithTimeout(d))

		suite.Equal(d, m.timeout)
	}
}

// withoutUsername points the mailer to the server with no username.
func (suite *smtpMailerTestSuite) withoutUsername() {
	suite.mailer = NewSMTPMailer("", "", "127.0.0.1", "My App", "noreply@myapp.com", suite.server.port())
}

func (suite *smtpMailerTestSuite) setServer(change func(s *fakeSMTPServer)) {
	suite.server.mu.Lock()
	defer suite.server.mu.Unlock()
	change(suite.server)
}

func (suite *smtpMailerTestSuite) Test_GivenNoUsername_WhenSendHTML_ThenItIsSentWithoutAuthenticating() {
	for _, noAuth := range []bool{false, true} {
		suite.setServer(func(s *fakeSMTPServer) { s.noAuth, s.auth, s.data = noAuth, "", "" })
		suite.withoutUsername()

		suite.Require().NoError(suite.send(context.Background()), "server offers AUTH: %v", !noAuth)

		suite.Nil(suite.mailer.auth)
		suite.server.mu.Lock()
		suite.Empty(suite.server.auth, "no AUTH command")
		suite.server.mu.Unlock()
		_, body := suite.receivedMessage()
		suite.Equal("<h1>Hello, John</h1>\r\n", body)
	}
}

func (suite *smtpMailerTestSuite) Test_GivenAUsernameAndAServerWithoutAuth_WhenSendHTML_ThenItFails() {
	suite.setServer(func(s *fakeSMTPServer) { s.noAuth = true })

	err := suite.send(context.Background())

	suite.ErrorIs(err, ErrAuthNotSupported)
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) Test_GivenAServerOfferingStartTLS_WhenSendHTML_ThenItUpgradesFirst() {
	suite.setServer(func(s *fakeSMTPServer) { s.offerStartTLS = true })

	err := suite.send(context.Background())

	suite.Require().Error(err)
	suite.Contains(err.Error(), "454", "the refused STARTTLS fails the send")
	suite.server.mu.Lock()
	suite.True(suite.server.startTLSAsked)
	suite.server.mu.Unlock()
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) Test_GivenASilentServer_WhenSendHTMLPastTheTimeout_ThenItFailsAtTheTimeout() {
	suite.setServer(func(s *fakeSMTPServer) { s.greetingDelay = time.Second })
	suite.mailer.timeout = 50 * time.Millisecond

	start := time.Now()
	err := suite.send(context.Background())

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Less(time.Since(start), 500*time.Millisecond, "returns at the timeout, not when the server answers")
}

func (suite *smtpMailerTestSuite) Test_GivenAServerStalledOnTheMessage_WhenSendHTMLPastTheTimeout_ThenItFailsAtTheTimeout() {
	suite.setServer(func(s *fakeSMTPServer) { s.dataDelay = time.Second })
	suite.mailer.timeout = 100 * time.Millisecond

	start := time.Now()
	err := suite.send(context.Background())

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Less(time.Since(start), 600*time.Millisecond, "returns at the timeout, not when the server answers")
}

func (suite *smtpMailerTestSuite) Test_GivenASendThatTimedOut_WhenTheServerAnswersLater_ThenNothingIsSent() {
	suite.setServer(func(s *fakeSMTPServer) { s.greetingDelay = 200 * time.Millisecond })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	suite.Require().ErrorIs(suite.send(ctx), context.DeadlineExceeded)

	time.Sleep(500 * time.Millisecond)
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) TestSendHTML() {
	suite.Require().NoError(suite.send(context.Background()))

	suite.server.mu.Lock()
	suite.Equal("\x00user\x00secret", suite.server.auth, "authenticates with AUTH PLAIN")
	suite.Equal("noreply@myapp.com", suite.server.from)
	suite.Equal([]string{"john@example.com"}, suite.server.rcpt)
	suite.server.mu.Unlock()

	msg, body := suite.receivedMessage()

	from, err := msg.Header.AddressList("From")
	suite.Require().NoError(err)
	suite.Equal([]*mail.Address{{Name: "My App", Address: "noreply@myapp.com"}}, from)
	suite.Equal("john@example.com", msg.Header.Get("To"))
	suite.Equal("Welcome", msg.Header.Get("Subject"), "ASCII subject is not encoded")
	suite.Equal("1.0", msg.Header.Get("MIME-Version"))
	suite.Equal(`text/html; charset="UTF-8"`, msg.Header.Get("Content-Type"))
	suite.Equal("<h1>Hello, John</h1>\r\n", body)
}

func (suite *smtpMailerTestSuite) TestSendHTMLEncodesNonASCIISubject() {
	suite.Require().NoError(suite.mailer.SendHTML(context.Background(), "john@example.com", "Redefinição de senha", "<p>hi</p>"))

	msg, _ := suite.receivedMessage()
	raw := msg.Header.Get("Subject")

	suite.True(strings.HasPrefix(raw, "=?UTF-8?q?"), "subject must be RFC 2047 encoded, got %q", raw)
	suite.Equal("Redefinição de senha", suite.decodeHeader(raw))
}

func (suite *smtpMailerTestSuite) TestSendHTMLEncodesNonASCIIFromName() {
	suite.mailer.cfg.fromName = "Equipe São Paulo"

	suite.Require().NoError(suite.send(context.Background()))

	msg, _ := suite.receivedMessage()
	from, err := msg.Header.AddressList("From") // decodes RFC 2047 names
	suite.Require().NoError(err)
	suite.Equal("Equipe São Paulo", from[0].Name)
	suite.NotContains(msg.Header.Get("From"), "São", "name must be encoded in the raw header")
}

func (suite *smtpMailerTestSuite) TestSendHTMLDateHeader() {
	fixed := time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)
	suite.mailer.now = func() time.Time { return fixed }

	suite.Require().NoError(suite.send(context.Background()))

	msg, _ := suite.receivedMessage()
	date, err := msg.Header.Date()
	suite.Require().NoError(err)
	suite.True(fixed.Equal(date), "got %v", date)
}

func (suite *smtpMailerTestSuite) TestSendHTMLMessageIDHeader() {
	suite.Require().NoError(suite.send(context.Background()))
	first, _ := suite.receivedMessage()

	suite.Require().NoError(suite.send(context.Background()))
	second, _ := suite.receivedMessage()

	id := first.Header.Get("Message-ID")
	suite.Regexp(`^<[0-9a-f]{32}@myapp\.com>$`, id, "uses the sender domain")
	suite.NotEqual(id, second.Header.Get("Message-ID"), "each message has its own id")
}

func (suite *smtpMailerTestSuite) TestNewMessageIDWithoutSenderDomain() {
	for _, fromEmail := range []string{"", "noreply", "noreply@"} {
		suite.mailer.cfg.fromEmail = fromEmail

		id, err := suite.mailer.newMessageID()

		suite.Require().NoError(err)
		suite.Regexp(`^<[0-9a-f]{32}@localhost>$`, id, "fromEmail %q", fromEmail)
	}
}

func (suite *smtpMailerTestSuite) TestSendHTMLRejectsLineBreakInHeaders() {
	cases := map[string]struct{ to, subject, fromName string }{
		"to":         {"john@example.com\r\nBcc: spy@evil.com", "Welcome", "My App"},
		"subject":    {"john@example.com", "Welcome\r\nBcc: spy@evil.com", "My App"},
		"subject LF": {"john@example.com", "Welcome\nBcc: spy@evil.com", "My App"},
		"from name":  {"john@example.com", "Welcome", "My App\r\nBcc: spy@evil.com"},
	}

	for name, tc := range cases {
		suite.mailer.cfg.fromName = tc.fromName

		err := suite.mailer.SendHTML(context.Background(), tc.to, tc.subject, "<p>hi</p>")

		suite.ErrorIs(err, ErrInvalidHeader, name)
	}
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) Test_GivenALineBreakInTheSenderEmail_WhenSendHTML_ThenItIsRejected() {
	suite.mailer.cfg.fromEmail = "noreply@myapp.com\r\nBcc: spy@evil.com"

	err := suite.send(context.Background())

	suite.ErrorIs(err, ErrInvalidHeader)
	suite.Contains(err.Error(), "from email")
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) TestSendHTMLCanceledContext() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := suite.send(ctx)

	suite.ErrorIs(err, context.Canceled)
	suite.assertNothingSent()
}

func (suite *smtpMailerTestSuite) TestSendHTMLTimeout() {
	suite.server.mu.Lock()
	suite.server.greetingDelay = 500 * time.Millisecond
	suite.server.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := suite.send(ctx)

	suite.ErrorIs(err, context.DeadlineExceeded)
	suite.Less(time.Since(start), 500*time.Millisecond, "returns before the server answers")
}

func (suite *smtpMailerTestSuite) TestSendHTMLRecipientRejected() {
	suite.server.mu.Lock()
	suite.server.rejectRcpt = true
	suite.server.mu.Unlock()

	err := suite.send(context.Background())

	suite.Require().Error(err)
	suite.Contains(err.Error(), "550")
}

func (suite *smtpMailerTestSuite) TestSendHTMLServerUnreachable() {
	suite.server.close()

	err := suite.send(context.Background())

	suite.Require().Error(err)
	var opErr *net.OpError
	suite.True(errors.As(err, &opErr), "connection error, got %v", err)
}

func (suite *smtpMailerTestSuite) TestRenderTemplate() {
	html, err := suite.mailer.RenderTemplate(
		`<p>Hello, {{ .Name }}! <a href="{{ .URL }}">Activate</a></p>`,
		map[string]string{"Name": "John", "URL": "https://myapp.com/activate?token=abc"},
	)

	suite.Require().NoError(err)
	suite.Equal(`<p>Hello, John! <a href="https://myapp.com/activate?token=abc">Activate</a></p>`, html)
}

func (suite *smtpMailerTestSuite) TestRenderTemplateEscapesHTML() {
	html, err := suite.mailer.RenderTemplate(`<p>{{ .Name }}</p>`, map[string]string{"Name": "<script>alert(1)</script>"})

	suite.Require().NoError(err)
	suite.Equal(`<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`, html)
}

func (suite *smtpMailerTestSuite) TestRenderTemplateParseError() {
	html, err := suite.mailer.RenderTemplate(`<p>{{ .Name </p>`, nil)

	suite.Error(err)
	suite.Empty(html)
}

func (suite *smtpMailerTestSuite) TestRenderTemplateExecuteError() {
	data := struct{ Name string }{Name: "John"}

	html, err := suite.mailer.RenderTemplate(`<p>{{ .Missing }}</p>`, data)

	suite.Error(err)
	suite.Empty(html)
}
