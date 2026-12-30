package campaigns

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func smtpFixture(t *testing.T, disconnect bool) (string, int, <-chan string) {
	t.Helper()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { listener.Close() })
	messages := make(chan string, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		fmt.Fprint(conn, "220 local.test SMTP\r\n")
		for {
			line, e := reader.ReadString('\n')
			if e != nil {
				return
			}
			command := strings.ToUpper(strings.Fields(line)[0])
			switch command {
			case "EHLO", "HELO":
				fmt.Fprint(conn, "250 local.test\r\n")
			case "MAIL", "RCPT", "NOOP", "RSET":
				fmt.Fprint(conn, "250 OK\r\n")
			case "DATA":
				fmt.Fprint(conn, "354 End with dot\r\n")
				var body strings.Builder
				for {
					line, e := reader.ReadString('\n')
					if e != nil {
						return
					}
					if line == ".\r\n" {
						break
					}
					body.WriteString(line)
				}
				messages <- body.String()
				if disconnect {
					return
				}
				fmt.Fprint(conn, "250 Message accepted\r\n")
			case "QUIT":
				fmt.Fprint(conn, "221 Bye\r\n")
				return
			default:
				fmt.Fprint(conn, "500 Not supported\r\n")
			}
		}
	}()
	host, p, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(p)
	return host, port, messages
}
func TestRealLocalSMTPAndAmbiguousAcceptance(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprint(disconnect), func(t *testing.T) {
			host, port, messages := smtpFixture(t, disconnect)
			p := Profile{Mode: "smtp", Host: host, Port: port, Security: "local"}
			m := Message{FromName: "Security team", FromEmail: "training@example.invalid", To: "person@example.invalid", Subject: "Authorized exercise", Text: "Test message", HTML: "<p>Test message</p>", ID: "local-test@example.invalid"}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			outcome := SMTPSender{}.Send(ctx, p, "", m)
			expected := "sent"
			if disconnect {
				expected = "uncertain"
			}
			if outcome != expected {
				t.Fatalf("got %s, want %s", outcome, expected)
			}
			select {
			case body := <-messages:
				if !strings.Contains(body, "person@example.invalid") || !strings.Contains(body, "multipart/alternative") {
					t.Fatal("invalid MIME message")
				}
			case <-ctx.Done():
				t.Fatal("local SMTP received no message")
			}
		})
	}
}
func TestSMTPRequiresTLSForRemoteMode(t *testing.T) {
	host, port, messages := smtpFixture(t, false)
	p := Profile{Mode: "smtp", Host: host, Port: port, Security: "starttls"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	outcome := SMTPSender{}.Send(ctx, p, "", Message{FromEmail: "from@example.invalid", To: "to@example.invalid", Subject: "test", Text: "test"})
	if outcome != "failed" {
		t.Fatal("SMTP without required TLS accepted")
	}
	select {
	case <-messages:
		t.Fatal("message sent before TLS")
	default:
	}
}
