package otp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"healthmata/internal/config"
)

const (
	mailTransportTimeout = 8 * time.Second
	maxMailErrBytes      = 1024
	smtpImplicitTLSPort  = "465"
)

// EmailSender defines the delivery contract for authentication OTP emails.
type EmailSender interface {
	Send(ctx context.Context, toEmail, subject, textBody string) error
}

// NewEmailSender selects Brevo HTTPS API delivery (Render Free safe, port 443) when MAIL_API_KEY is set,
// falls back to standard SMTP when SMTP_HOST is set, or logs skipped delivery in local/dev environments.
func NewEmailSender(cfg config.MailConfig) EmailSender {
	if strings.TrimSpace(cfg.APIKey) != "" {
		return &BrevoMailSender{
			APIURL:    strings.TrimSpace(cfg.APIURL),
			APIKey:    strings.TrimSpace(cfg.APIKey),
			FromEmail: strings.TrimSpace(cfg.FromEmail),
			FromName:  strings.TrimSpace(cfg.FromName),
			Client:    &http.Client{Timeout: mailTransportTimeout},
		}
	}
	if strings.TrimSpace(cfg.SMTPHost) != "" {
		return &SMTPSender{
			Host:      strings.TrimSpace(cfg.SMTPHost),
			Port:      strings.TrimSpace(cfg.SMTPPort),
			Username:  strings.TrimSpace(cfg.Username),
			Password:  cfg.Password,
			FromEmail: strings.TrimSpace(cfg.FromEmail),
			FromName:  strings.TrimSpace(cfg.FromName),
			Timeout:   mailTransportTimeout,
		}
	}
	return &LogEmailSender{}
}

// BrevoMailSender delivers OTP emails via Brevo Transactional Email HTTPS API (port 443).
type BrevoMailSender struct {
	APIURL    string
	APIKey    string
	FromEmail string
	FromName  string
	Client    *http.Client
}

func (s *BrevoMailSender) Send(ctx context.Context, toEmail, subject, textBody string) error {
	fromEmail := sanitizeHeader(s.FromEmail)
	if fromEmail == "" {
		return errors.New("mail sender email (MAIL_FROM_EMAIL) is required")
	}

	sender := map[string]string{"email": fromEmail}
	if fromName := sanitizeHeader(s.FromName); fromName != "" {
		sender["name"] = fromName
	}

	payload := map[string]any{
		"sender":      sender,
		"to":          []map[string]string{{"email": sanitizeHeader(toEmail)}},
		"subject":     sanitizeHeader(subject),
		"textContent": textBody,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.APIURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("api-key", s.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: mailTransportTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxMailErrBytes))
		return fmt.Errorf("brevo mail provider returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// SMTPSender delivers email over SMTP with context cancellation, bounded deadline, STARTTLS (587) and implicit TLS (465).
type SMTPSender struct {
	Host      string
	Port      string
	Username  string
	Password  string
	FromEmail string
	FromName  string
	Timeout   time.Duration
}

func (s *SMTPSender) Send(ctx context.Context, toEmail, subject, textBody string) error {
	host := sanitizeHeader(s.Host)
	if host == "" {
		return errors.New("smtp host (SMTP_HOST) is required")
	}
	port := sanitizeHeader(s.Port)
	if port == "" {
		port = config.DefaultSMTPPort
	}
	fromAddr := sanitizeHeader(s.FromEmail)
	if fromAddr == "" {
		fromAddr = sanitizeHeader(s.Username)
	}
	if fromAddr == "" {
		return errors.New("mail sender email (MAIL_FROM_EMAIL or SMTP_USERNAME) is required")
	}

	timeout := s.Timeout
	if timeout <= 0 {
		timeout = mailTransportTimeout
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := dialSMTPConn(opCtx, host, port, timeout)
	if err != nil {
		return err
	}
	if deadline, ok := opCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()

	if port != smtpImplicitTLSPort {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
				return err
			}
		}
	}
	if s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return err
		}
	}

	toAddr := sanitizeHeader(toEmail)
	if err := client.Mail(fromAddr); err != nil {
		return err
	}
	if err := client.Rcpt(toAddr); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(buildSMTPMessage(fromAddr, s.FromName, toAddr, sanitizeHeader(subject), textBody))); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func dialSMTPConn(ctx context.Context, host, port string, timeout time.Duration) (net.Conn, error) {
	addr := net.JoinHostPort(host, port)
	baseDialer := &net.Dialer{Timeout: timeout}
	if port == smtpImplicitTLSPort {
		tlsDialer := &tls.Dialer{
			NetDialer: baseDialer,
			Config:    &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		}
		return tlsDialer.DialContext(ctx, "tcp", addr)
	}
	return baseDialer.DialContext(ctx, "tcp", addr)
}

func buildSMTPMessage(fromAddr, fromName, toAddr, subject, textBody string) string {
	fromHeader := fromAddr
	if cleanName := sanitizeHeader(fromName); cleanName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", cleanName, fromAddr)
	}
	return strings.Join([]string{
		"From: " + fromHeader,
		"To: " + toAddr,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"",
		textBody,
	}, "\r\n")
}

// LogEmailSender is a safe no-op dev adapter when no mail provider is configured (never logs OTPs/PII).
type LogEmailSender struct{}

func (s *LogEmailSender) Send(ctx context.Context, _ string, subject, _ string) error {
	slog.InfoContext(ctx, "auth_email_delivery_stub", "subject", sanitizeHeader(subject))
	return nil
}

// sanitizeHeader strips CR/LF to prevent email header injection.
func sanitizeHeader(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}
