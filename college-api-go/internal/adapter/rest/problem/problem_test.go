package problem

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

func TestValidationBecomes400WithSpringStyleDetail(t *testing.T) {
	p := fromHuma(http.StatusUnprocessableEntity, "validation failed", "/api/x", []error{
		&huma.ErrorDetail{Location: "body.title", Message: "must not be blank"},
		&huma.ErrorDetail{Location: "query.size", Message: "expected number <= 100"},
	})
	if p.Status != 400 || p.Title != "Bad Request" || p.Type != "about:blank" {
		t.Fatalf("got %+v", p)
	}
	if p.Detail != "title: must not be blank, size: expected number <= 100" {
		t.Fatalf("detail %q", p.Detail)
	}
	if p.Instance != "/api/x" || p.ContentType("") != ContentType {
		t.Fatalf("got %+v", p)
	}
}

func TestDetailWithoutFieldsKeepsMessage(t *testing.T) {
	p := fromHuma(http.StatusNotFound, "Notice not found with id: 9", "", nil)
	if p.Detail != "Notice not found with id: 9" || p.Status != 404 {
		t.Fatalf("got %+v", p)
	}
	p = fromHuma(http.StatusBadRequest, "x", "", []error{&huma.ErrorDetail{Location: "body", Message: "missing"}})
	if p.Detail != "missing" {
		t.Fatalf("got %q", p.Detail)
	}
}

func TestServerErrorsHideCause(t *testing.T) {
	p := fromHuma(http.StatusInternalServerError, "boom", "", []error{errors.New("pq: secret details")})
	if p.Detail != InternalErrorDetail {
		t.Fatalf("leaked detail %q", p.Detail)
	}
}

func TestWrite(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, httptest.NewRequest("GET", "/api/y", http.NoBody), http.StatusForbidden, "Access Denied")
	want := `{"type":"about:blank","title":"Forbidden","status":403,"detail":"Access Denied","instance":"/api/y"}` + "\n"
	if rec.Body.String() != want || rec.Header().Get("Content-Type") != ContentType {
		t.Fatalf("got %s", rec.Body)
	}
}
