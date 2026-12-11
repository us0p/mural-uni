package notice

import (
	"context"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
)

// Mailer sends one email (satisfied by the Resend client).
type Mailer interface {
	Send(ctx context.Context, to, subject, html string) error
}

// Subscribers lists the users subscribed to a category.
type Subscribers interface {
	ListSubscribers(ctx context.Context, categoryID int) ([]domain.Subscriber, error)
}

// NotifierOptions tune the background worker. Zero values pick defaults.
type NotifierOptions struct {
	FrontendURL string
	Workers     int           // default 2
	QueueSize   int           // default 100
	JobTimeout  time.Duration // default 2 minutes per notice
}

// MailNotifier emails a new notice to its category's subscribers in the
// background, after the notice was committed. The queue is bounded: when it
// is full the notification is dropped and logged, so the request is never
// blocked. Every error is logged and swallowed, as the legacy service did.
type MailNotifier struct {
	subscribers Subscribers
	mailer      Mailer
	frontendURL string
	timeout     time.Duration
	jobs        chan domain.Notice
	wg          sync.WaitGroup
	mu          sync.RWMutex
	closed      bool
}

var _ Notifier = (*MailNotifier)(nil)

// NewMailNotifier starts the workers. They stop taking new jobs when ctx is
// canceled; Close drains the queue and waits for them.
func NewMailNotifier(ctx context.Context, subs Subscribers, mailer Mailer, opts NotifierOptions) *MailNotifier {
	if opts.Workers <= 0 {
		opts.Workers = 2
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = 100
	}
	if opts.JobTimeout <= 0 {
		opts.JobTimeout = 2 * time.Minute
	}
	m := &MailNotifier{
		subscribers: subs, mailer: mailer, frontendURL: opts.FrontendURL, timeout: opts.JobTimeout,
		jobs: make(chan domain.Notice, opts.QueueSize),
	}
	// Mail delivery must outlive the request and survive the shutdown signal
	// for jobs already running.
	base := context.WithoutCancel(ctx)
	for range opts.Workers {
		m.wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case n, ok := <-m.jobs:
					if !ok {
						return
					}
					m.process(base, n)
				}
			}
		})
	}
	return m
}

// NoticeCreated enqueues the notifications for n without blocking.
func (m *MailNotifier) NoticeCreated(n domain.Notice) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		slog.Warn("notice notifier closed, dropping notifications", "noticeId", n.ID)
		return
	}
	select {
	case m.jobs <- n:
	default:
		slog.Warn("notice notification queue full, dropping notifications", "noticeId", n.ID)
	}
}

// Close stops accepting jobs, lets the workers finish the queued ones and
// waits for them.
func (m *MailNotifier) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		close(m.jobs)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *MailNotifier) process(base context.Context, n domain.Notice) {
	ctx, cancel := context.WithTimeout(base, m.timeout)
	defer cancel()
	subs, err := m.subscribers.ListSubscribers(ctx, n.Category.ID)
	if err != nil {
		slog.Warn("failed to dispatch notice notifications", "noticeId", n.ID, "err", err)
		return
	}
	if len(subs) == 0 {
		return
	}
	noticeURL := m.frontendURL + "/blog/" + strconv.Itoa(n.ID)
	preferencesURL := m.frontendURL + "/aluno/preferencias"
	subject := NotificationSubject(n.Title)
	for _, sub := range subs {
		body := NotificationHTML(sub.Username, n.Title, n.Category.Name, noticeURL, preferencesURL)
		if err := m.mailer.Send(ctx, sub.Email, subject, body); err != nil {
			slog.Warn("failed to send notice notification", "noticeId", n.ID, "err", err)
		}
	}
}

// NotificationSubject is the legacy subject line.
func NotificationSubject(title string) string {
	return "Novo aviso: " + title + " - Portal Universitário"
}

// notificationText is the legacy plain-text body (ResendEmailAdapter).
const notificationText = `Olá, %USERNAME%!

Um novo aviso foi publicado na categoria "%CATEGORY%":

%TITLE%

Acesse o aviso pelo link abaixo:
%NOTICE_URL%

Se não quiser mais receber notificações desta categoria, acesse suas preferências:
%PREFERENCES_URL%

Atenciosamente,
Portal Universitário
`

// NotificationHTML renders the legacy plain-text body as HTML: every value is
// escaped and line breaks become <br>.
func NotificationHTML(username, title, category, noticeURL, preferencesURL string) string {
	text := strings.NewReplacer(
		"%USERNAME%", html.EscapeString(username),
		"%CATEGORY%", html.EscapeString(category),
		"%TITLE%", html.EscapeString(title),
		"%NOTICE_URL%", html.EscapeString(noticeURL),
		"%PREFERENCES_URL%", html.EscapeString(preferencesURL),
	).Replace(strings.ReplaceAll(notificationText, `"`, "&quot;"))
	return strings.ReplaceAll(text, "\n", "<br>\n")
}
