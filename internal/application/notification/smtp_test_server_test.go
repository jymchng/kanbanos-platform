package notification_test

import (
	"encoding/base64"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// capturedMail is one DATA payload the test server accepted.
type capturedMail struct {
	From string
	To   []string
	Data string
}

// smtpTestServer is a minimal SMTP server for sender tests. It speaks just
// enough of the protocol for net/smtp: EHLO, AUTH PLAIN/LOGIN, MAIL, RCPT,
// DATA and QUIT. silent accepts connections but never greets, which makes the
// client hit its deadline.
type smtpTestServer struct {
	ln       net.Listener
	authUser string
	authPass string
	silent   bool

	mu       sync.Mutex
	messages []capturedMail
}

func newSMTPTestServer(t *testing.T, authUser, authPass string, silent bool) *smtpTestServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &smtpTestServer{ln: ln, authUser: authUser, authPass: authPass, silent: silent}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

// hostPort returns the server address in the shape EmailConfig expects.
func (s *smtpTestServer) hostPort() (string, int) {
	host, portStr, _ := net.SplitHostPort(s.ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func (s *smtpTestServer) received() []capturedMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedMail, len(s.messages))
	copy(out, s.messages)
	return out
}

func (s *smtpTestServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *smtpTestServer) handle(conn net.Conn) {
	defer conn.Close()
	if s.silent {
		_, _ = io.Copy(io.Discard, conn)
		return
	}
	tp := textproto.NewConn(conn)
	defer tp.Close()
	if err := tp.PrintfLine("220 test ESMTP ready"); err != nil {
		return
	}
	var from string
	var to []string
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			_ = tp.PrintfLine("250-test")
			_ = tp.PrintfLine("250-AUTH PLAIN LOGIN")
			_ = tp.PrintfLine("250 OK")
		case strings.HasPrefix(upper, "HELO"):
			_ = tp.PrintfLine("250 test")
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(line[len("AUTH PLAIN"):])
			raw, _ := base64.StdEncoding.DecodeString(payload)
			parts := strings.Split(string(raw), "\x00")
			if len(parts) >= 3 && parts[1] == s.authUser && parts[2] == s.authPass {
				_ = tp.PrintfLine("235 2.7.0 Authentication successful")
			} else {
				_ = tp.PrintfLine("535 5.7.8 Authentication credentials invalid")
			}
		case strings.HasPrefix(upper, "MAIL FROM:"):
			from = strings.TrimSpace(line[len("MAIL FROM:"):])
			_ = tp.PrintfLine("250 2.1.0 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			to = append(to, strings.TrimSpace(line[len("RCPT TO:"):]))
			_ = tp.PrintfLine("250 2.1.5 OK")
		case strings.HasPrefix(upper, "DATA"):
			_ = tp.PrintfLine("354 End data with <CR><LF>.<CR><LF>")
			data, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.messages = append(s.messages, capturedMail{From: from, To: to, Data: string(data)})
			s.mu.Unlock()
			_ = tp.PrintfLine("250 2.0.0 OK queued")
		case strings.HasPrefix(upper, "QUIT"):
			_ = tp.PrintfLine("221 2.0.0 Bye")
			return
		case strings.HasPrefix(upper, "RSET"), strings.HasPrefix(upper, "NOOP"):
			_ = tp.PrintfLine("250 OK")
		default:
			_ = tp.PrintfLine("250 OK")
		}
	}
}
