package email

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// Message is a fully-addressed, rendered email handed to a Sender.
type Message struct {
	To      string
	Subject string
	HTML    string
	Text    string
}

// Sender delivers a rendered email. Implementations: SMTPSender (real transport)
// and LogSender (dev fallback, no infrastructure).
type Sender interface {
	Send(ctx context.Context, msg Message) error
	// Name identifies the transport for logs/observability.
	Name() string
}

// SMTPConfig configures the SMTP transport.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string // e.g. "Business Lens <no-reply@example.com>"
}

// NewSender returns an SMTPSender when a host is configured, otherwise a
// LogSender so the stack runs with zero email infrastructure in development
// (matching the "delivery logged in dev" convention of Phases 8/13).
func NewSender(cfg SMTPConfig, logger *slog.Logger) Sender {
	if strings.TrimSpace(cfg.Host) == "" {
		logger.Info("email: SMTP not configured, using log sender (emails will not be delivered)")
		return &LogSender{logger: logger, from: orDefault(cfg.From, defaultFrom)}
	}
	return &SMTPSender{cfg: cfg, logger: logger}
}

const defaultFrom = "Business Lens <no-reply@business-lens.local>"

// LogSender writes a one-line record of each email instead of sending it. Used
// in dev; the full rendered body stays in the outbox row for inspection.
type LogSender struct {
	logger *slog.Logger
	from   string
}

func (s *LogSender) Name() string { return "log" }

func (s *LogSender) Send(ctx context.Context, msg Message) error {
	s.logger.InfoContext(ctx, "email (log sender, not delivered)",
		"from", s.from, "to", msg.To, "subject", msg.Subject)
	return nil
}

// SMTPSender delivers over SMTP with STARTTLS and optional PLAIN auth.
type SMTPSender struct {
	cfg    SMTPConfig
	logger *slog.Logger
}

func (s *SMTPSender) Name() string { return "smtp" }

func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	from := orDefault(s.cfg.From, defaultFrom)
	addr := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))
	raw := buildMIME(from, msg)

	// Dial with the context deadline so a hung server cannot block the drainer.
	d := net.Dialer{Timeout: 15 * time.Second}
	if deadline, ok := ctx.Deadline(); ok {
		d.Deadline = deadline
	}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("email: dial %s: %w", addr, err)
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("email: smtp client: %w", err)
	}
	defer func() { _ = c.Quit() }()

	// Upgrade to TLS when the server offers it (submission ports 587/25).
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("email: starttls: %w", err)
		}
	}
	if s.cfg.Username != "" {
		auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("email: auth: %w", err)
		}
	}
	if err := c.Mail(senderAddress(from)); err != nil {
		return fmt.Errorf("email: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(msg.To); err != nil {
		return fmt.Errorf("email: RCPT TO: %w", err)
	}
	wc, err := c.Data()
	if err != nil {
		return fmt.Errorf("email: DATA: %w", err)
	}
	if _, err := wc.Write(raw); err != nil {
		_ = wc.Close()
		return fmt.Errorf("email: write body: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("email: close body: %w", err)
	}
	return nil
}

// buildMIME assembles a multipart/alternative message (plain text + HTML) so
// every client renders a readable version.
func buildMIME(from string, msg Message) []byte {
	boundary := "bl_" + fmt.Sprintf("%d", time.Now().UnixNano())
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", msg.To)
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", msg.Subject))
	b.WriteString("MIME-Version: 1.0\r\n")
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)

	fmt.Fprintf(&b, "--%s\r\n", boundary)
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(msg.Text)
	b.WriteString("\r\n")

	fmt.Fprintf(&b, "--%s\r\n", boundary)
	b.WriteString("Content-Type: text/html; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(msg.HTML)
	b.WriteString("\r\n")

	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return []byte(b.String())
}

// senderAddress extracts the bare address from a "Name <addr>" From header, as
// required by the SMTP MAIL FROM command.
func senderAddress(from string) string {
	if i := strings.LastIndex(from, "<"); i >= 0 {
		if j := strings.LastIndex(from, ">"); j > i {
			return from[i+1 : j]
		}
	}
	return strings.TrimSpace(from)
}
