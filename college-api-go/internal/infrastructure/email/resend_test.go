package email

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSend(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New("re_key", "from@x").WithEndpoint(srv.URL)
	if err := c.Send(context.Background(), "to@x", "Hi", "<p>x</p>"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer re_key" || got["from"] != "from@x" || got["subject"] != "Hi" {
		t.Fatalf("auth=%q body=%v", auth, got)
	}
	if to, _ := got["to"].([]any); len(to) != 1 || to[0] != "to@x" {
		t.Fatalf("to=%v", got["to"])
	}
}

func TestSendErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad", http.StatusUnprocessableEntity)
	}))
	defer srv.Close()
	if err := New("k", "f").WithEndpoint(srv.URL).Send(context.Background(), "t", "s", "h"); err == nil {
		t.Fatal("want error")
	}
}

func TestDisabledDrops(t *testing.T) {
	c := New("", "f")
	if c.Enabled() || c.Send(context.Background(), "t", "s", "h") != nil {
		t.Fatal("disabled client must drop silently")
	}
}
