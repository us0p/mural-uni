// Package email sends transactional email through the Resend HTTP API
// (https://resend.com/docs/api-reference/emails/send-email). Without an API
// key it logs and drops messages, like the Java NoOpEmailAdapter.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
)

const defaultEndpoint = "https://api.resend.com/emails"

// Message is one email. HTML is the body.
type Message struct {
	To      string
	Subject string
	HTML    string
}

// Client sends Messages. It satisfies every use-case mailer port with the
// method Send(ctx, to, subject, html string) error.
type Client struct {
	apiKey   string
	from     string
	endpoint string
	http     *http.Client
}

// New returns a Client. An empty apiKey yields a client that only logs.
func New(apiKey, from string) *Client {
	return &Client{apiKey: apiKey, from: from, endpoint: defaultEndpoint, http: &http.Client{Timeout: 15 * time.Second}}
}

// WithEndpoint overrides the API URL (tests).
func (c *Client) WithEndpoint(url string) *Client { c.endpoint = url; return c }

// Enabled reports whether emails are actually delivered.
func (c *Client) Enabled() bool { return c.apiKey != "" }

// Send delivers one email.
func (c *Client) Send(ctx context.Context, to, subject, html string) error {
	if !c.Enabled() {
		slog.InfoContext(ctx, "email disabled (RESEND_API_KEY unset), dropping message", "subject", subject)
		return nil
	}
	body, err := json.Marshal(map[string]any{"from": c.from, "to": []string{to}, "subject": subject, "html": html})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("resend: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("resend: status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}
