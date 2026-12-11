package notice_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/notice"
)

type sent struct{ to, subject, html string }

type fakeMailer struct {
	mu      sync.Mutex
	sent    []sent
	failFor string
	block   chan struct{}
}

func (m *fakeMailer) Send(_ context.Context, to, subject, html string) error {
	if m.block != nil {
		<-m.block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if to == m.failFor {
		return errors.New("resend down")
	}
	m.sent = append(m.sent, sent{to, subject, html})
	return nil
}

type fakeSubs struct {
	byCategory map[int][]domain.Subscriber
	err        error
}

func (f fakeSubs) ListSubscribers(_ context.Context, categoryID int) ([]domain.Subscriber, error) {
	return f.byCategory[categoryID], f.err
}

func eventNotice(id int) domain.Notice {
	return domain.Notice{ID: id, Title: "Semana <b>", Category: domain.NoticeCategory{ID: 2, Name: "evento"}}
}

func TestMailNotifierSendsToEverySubscriber(t *testing.T) {
	mailer := &fakeMailer{failFor: "fail@x"}
	subs := fakeSubs{byCategory: map[int][]domain.Subscriber{2: {
		{Email: "a@x", Username: "ana"}, {Email: "fail@x", Username: "bob"}, {Email: "c@x", Username: "cid"},
	}}}
	n := notice.NewMailNotifier(context.Background(), subs, mailer, notice.NotifierOptions{FrontendURL: "https://uni.example"})
	n.NoticeCreated(eventNotice(5))
	n.NoticeCreated(domain.Notice{ID: 6, Category: domain.NoticeCategory{ID: 1}}) // no subscribers
	n.Close()

	if len(mailer.sent) != 2 {
		t.Fatalf("one failure must not stop the others: %+v", mailer.sent)
	}
	got := mailer.sent[0]
	if got.to != "a@x" || got.subject != "Novo aviso: Semana <b> - Portal Universitário" {
		t.Fatalf("sent %+v", got)
	}
	want := "Olá, ana!<br>\n<br>\n" +
		"Um novo aviso foi publicado na categoria &quot;evento&quot;:<br>\n<br>\n" +
		"Semana &lt;b&gt;<br>\n<br>\n" +
		"Acesse o aviso pelo link abaixo:<br>\nhttps://uni.example/blog/5<br>\n<br>\n" +
		"Se não quiser mais receber notificações desta categoria, acesse suas preferências:<br>\n" +
		"https://uni.example/aluno/preferencias<br>\n<br>\n" +
		"Atenciosamente,<br>\nPortal Universitário<br>\n"
	if got.html != want {
		t.Fatalf("html:\n%s\nwant:\n%s", got.html, want)
	}
}

func TestMailNotifierSubscriberLookupErrorIsSwallowed(t *testing.T) {
	mailer := &fakeMailer{}
	n := notice.NewMailNotifier(context.Background(), fakeSubs{err: errors.New("db")}, mailer, notice.NotifierOptions{})
	n.NoticeCreated(eventNotice(1))
	n.Close()
	if len(mailer.sent) != 0 {
		t.Fatal("nothing to send")
	}
}

func TestMailNotifierNeverBlocks(t *testing.T) {
	mailer := &fakeMailer{block: make(chan struct{})}
	subs := fakeSubs{byCategory: map[int][]domain.Subscriber{2: {{Email: "a@x", Username: "a"}}}}
	n := notice.NewMailNotifier(context.Background(), subs, mailer, notice.NotifierOptions{Workers: 1, QueueSize: 1})

	done := make(chan struct{})
	go func() {
		for i := range 10 { // worker busy + queue of 1: the rest are dropped
			n.NoticeCreated(eventNotice(i))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("NoticeCreated blocked on a full queue")
	}
	close(mailer.block)
	n.Close()
	if len(mailer.sent) == 0 || len(mailer.sent) > 2 {
		t.Fatalf("bounded queue: sent %d", len(mailer.sent))
	}
	n.NoticeCreated(eventNotice(99)) // after Close: dropped, no panic
}

func TestMailNotifierStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	n := notice.NewMailNotifier(ctx, fakeSubs{}, &fakeMailer{}, notice.NotifierOptions{})
	cancel()
	n.Close() // returns once the workers saw the cancellation
}

func TestNotificationHTMLEscapesValues(t *testing.T) {
	h := notice.NotificationHTML(`<script>`, "t&t", `"cat"`, "u", "p")
	if strings.Contains(h, "<script>") || !strings.Contains(h, "&lt;script&gt;") || !strings.Contains(h, "t&amp;t") {
		t.Fatalf("not escaped: %s", h)
	}
}
