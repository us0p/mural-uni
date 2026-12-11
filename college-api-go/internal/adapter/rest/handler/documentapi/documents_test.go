package documentapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/documentapi"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/adapter/rest/problem"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

type fakeUC struct {
	err       error
	upload    document.Upload
	uploads   int
	principal domain.Principal
	id        int
	content   string
	closed    bool
}

func (f *fakeUC) List(context.Context) ([]domain.Document, error) { return sampleDocs(), f.err }

func (f *fakeUC) ListPublic(context.Context) ([]domain.Document, error) {
	return sampleDocs()[:1], f.err
}

func (f *fakeUC) ListMine(_ context.Context, p domain.Principal) ([]domain.Document, error) {
	f.principal = p
	return sampleDocs()[1:], f.err
}

func (f *fakeUC) Upload(_ context.Context, u document.Upload) (domain.Document, error) {
	f.upload = u
	f.uploads++
	if f.err != nil {
		return domain.Document{}, f.err
	}
	return sampleDocs()[1], nil
}

type closer struct {
	*strings.Reader
	f *fakeUC
}

func (c closer) Close() error {
	c.f.closed = true
	return nil
}

func (f *fakeUC) dl(name string) (document.Download, error) {
	if f.err != nil {
		return document.Download{}, f.err
	}
	return document.Download{
		FileName: name, Content: closer{strings.NewReader(f.content), f}, Size: int64(len(f.content)),
	}, nil
}

func (f *fakeUC) Download(_ context.Context, id int, p domain.Principal) (document.Download, error) {
	f.id, f.principal = id, p
	return f.dl(`relatório "final".pdf`)
}

func (f *fakeUC) DownloadPublic(_ context.Context, id int) (document.Download, error) {
	f.id = id
	return f.dl("edital.pdf")
}

func (f *fakeUC) Delete(_ context.Context, id int) error {
	f.id = id
	return f.err
}

func sampleDocs() []domain.Document {
	desc := "Edital"
	return []domain.Document{
		{
			ID: 1, UserID: 1, Username: "admin", FileName: "edital.pdf", Description: &desc,
			FileSize: 10, BucketURL: "u1_edital.pdf", KnowledgeBase: true, IsPublic: true,
		},
		{
			ID: 2, UserID: 2, Username: "prof", FileName: "nota.txt", FileSize: 3, BucketURL: "u2_nota.txt",
			Recipient: &domain.DocumentRecipient{UserID: 3, Username: "aluno"},
		},
	}
}

const (
	doc1JSON = `{"id":1,"userId":1,"username":"admin","fileName":"edital.pdf","description":"Edital",` +
		`"fileSize":10,"bucketUrl":"u1_edital.pdf","knowledgeBase":true,"isPublic":true,` +
		`"recipientId":null,"recipientUsername":null}`
	doc2JSON = `{"id":2,"userId":2,"username":"prof","fileName":"nota.txt","description":null,` +
		`"fileSize":3,"bucketUrl":"u2_nota.txt","knowledgeBase":false,"isPublic":false,` +
		`"recipientId":3,"recipientUsername":"aluno"}`
)

// setup registers the routes; the "Role" request header selects the
// principal ("" = anonymous).
func setup(t *testing.T) (humatest.TestAPI, *fakeUC) {
	t.Helper()
	_, api := humatest.New(t, rest.Config(false))
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		if role := ctx.Header("Role"); role != "" {
			p := domain.Principal{UserID: 7, Username: "u", Role: role}
			ctx = huma.WithContext(ctx, middleware.WithPrincipal(ctx.Context(), p))
		}
		next(ctx)
	})
	uc := &fakeUC{content: "file-bytes"}
	documentapi.Register(api, uc)
	return api, uc
}

func asProblem(t *testing.T, r *http.Response, body []byte, status int, detail string) {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("status %d, want %d: %s", r.StatusCode, status, body)
	}
	if ct := r.Header.Get("Content-Type"); ct != problem.ContentType {
		t.Fatalf("content type %q", ct)
	}
	var p problem.Error
	if err := json.Unmarshal(body, &p); err != nil || p.Detail != detail || p.Status != status {
		t.Fatalf("problem %s, want detail %q", body, detail)
	}
}

func TestLists(t *testing.T) {
	api, uc := setup(t)
	tests := []struct {
		path, role string
		want       string
	}{
		{"/api/documents", "admin", "[" + doc1JSON + "," + doc2JSON + "]"},
		{"/api/documents", "professor", "[" + doc1JSON + "," + doc2JSON + "]"},
		{"/api/documents/public", "", "[" + doc1JSON + "]"},
		{"/api/documents/mine", "aluno", "[" + doc2JSON + "]"},
	}
	for _, tt := range tests {
		r := api.Get(tt.path, "Role: "+tt.role)
		if r.Code != http.StatusOK || strings.TrimSpace(r.Body.String()) != tt.want {
			t.Errorf("%s as %q: %d %s", tt.path, tt.role, r.Code, r.Body)
		}
	}
	if uc.principal.Role != "aluno" || uc.principal.UserID != 7 {
		t.Fatalf("mine principal %+v", uc.principal)
	}
}

func TestEmptyListIsArray(t *testing.T) {
	_, api := humatest.New(t, rest.Config(false))
	documentapi.Register(api, &emptyUC{})
	if r := api.Get("/api/documents/public"); strings.TrimSpace(r.Body.String()) != "[]" {
		t.Fatalf("got %s", r.Body)
	}
}

type emptyUC struct{ fakeUC }

var _ documentapi.UseCase = (*emptyUC)(nil)

func (*emptyUC) ListPublic(context.Context) ([]domain.Document, error) { return nil, nil }

func TestPreAuthorize(t *testing.T) {
	api, uc := setup(t)
	for _, role := range []string{"aluno", ""} {
		for _, req := range []*http.Request{
			newReq(t, http.MethodGet, "/api/documents", nil, ""),
			newReq(t, http.MethodDelete, "/api/documents/1", nil, ""),
			uploadReq(t, "/api/documents", "a.pdf", []byte("x")),
		} {
			req.Header.Set("Role", role)
			res, body := do(api, req)
			asProblem(t, res, body, http.StatusForbidden, "Access Denied")
		}
	}
	if uc.uploads != 0 || uc.id != 0 {
		t.Fatal("use case reached")
	}
	r := api.Get("/api/documents/mine")
	if r.Code != http.StatusForbidden {
		t.Fatalf("mine anonymous: %d", r.Code)
	}
}

func TestDeleteStatuses(t *testing.T) {
	api, uc := setup(t)
	r := api.Delete("/api/documents/5", "Role: professor")
	if r.Code != http.StatusNoContent || r.Body.Len() != 0 || uc.id != 5 {
		t.Fatalf("delete: %d %q", r.Code, r.Body)
	}
	uc.err = &domain.NotFoundError{Resource: "Document", ID: 5}
	res, body := do(api, newReq(t, http.MethodDelete, "/api/documents/5", nil, "admin"))
	asProblem(t, res, body, http.StatusNotFound, "Document not found with id: 5")
}

func TestDownloadHeadersAndBody(t *testing.T) {
	api, uc := setup(t)
	r := api.Get("/api/documents/4/download", "Role: aluno")
	if r.Code != http.StatusOK || r.Body.String() != "file-bytes" {
		t.Fatalf("download: %d %q", r.Code, r.Body)
	}
	h := r.Header()
	if h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Length") != "10" {
		t.Fatalf("headers %v", h)
	}
	// Stored name is re-sanitized, then rendered as Spring does.
	want := `attachment; filename="=?UTF-8?Q?relat=C3=B3rio_=5Ffinal=5F.pdf?="; ` +
		`filename*=UTF-8''relat%C3%B3rio%20_final_.pdf`
	if got := h.Get("Content-Disposition"); got != want {
		t.Fatalf("disposition\n got %s\nwant %s", got, want)
	}
	if uc.id != 4 || uc.principal.Role != "aluno" || !uc.closed {
		t.Fatalf("uc %+v", uc)
	}

	r = api.Get("/api/documents/public/3/download")
	if r.Code != http.StatusOK || r.Header().Get("Content-Disposition") !=
		`attachment; filename="=?UTF-8?Q?edital.pdf?="; filename*=UTF-8''edital.pdf` {
		t.Fatalf("public: %d %v", r.Code, r.Header())
	}
}

func TestDownloadErrors(t *testing.T) {
	api, uc := setup(t)
	uc.err = &domain.ForbiddenError{Message: "Access denied"}
	res, body := do(api, newReq(t, http.MethodGet, "/api/documents/4/download", nil, "aluno"))
	asProblem(t, res, body, http.StatusForbidden, "Access denied")

	uc.err = &domain.ForbiddenError{Message: "Document is not publicly accessible"}
	res, body = do(api, newReq(t, http.MethodGet, "/api/documents/public/4/download", nil, ""))
	asProblem(t, res, body, http.StatusForbidden, "Document is not publicly accessible")

	uc.err = &domain.NotFoundError{Resource: "Document", ID: 4}
	res, body = do(api, newReq(t, http.MethodGet, "/api/documents/public/4/download", nil, ""))
	asProblem(t, res, body, http.StatusNotFound, "Document not found with id: 4")

	uc.err = errors.New("disk gone")
	res, body = do(api, newReq(t, http.MethodGet, "/api/documents/4/download", nil, "admin"))
	asProblem(t, res, body, http.StatusInternalServerError, problem.InternalErrorDetail)
}

// ---- upload ----

func TestUploadCreated(t *testing.T) {
	api, uc := setup(t)
	req := uploadReq(t, "/api/documents?description=Hi&knowledgeBase=true&isPublic=true&recipientId=3",
		"a.pdf", []byte("%PDF"))
	req.Header.Set("Role", "professor")
	res, body := do(api, req)
	if res.StatusCode != http.StatusCreated || strings.TrimSpace(string(body)) != doc2JSON {
		t.Fatalf("upload: %d %s", res.StatusCode, body)
	}
	u := uc.upload
	if u.UploaderID != 7 || u.FileName != "a.pdf" || string(u.Content) != "%PDF" ||
		*u.Description != "Hi" || !u.KnowledgeBase || !u.IsPublic || *u.RecipientID != 3 {
		t.Fatalf("upload %+v", u)
	}
}

func TestUploadOptionalParams(t *testing.T) {
	api, uc := setup(t)
	for _, tt := range []struct {
		query     string
		desc      *string
		recipient bool
	}{
		{"", nil, false},
		{"?description=&recipientId=", new(string), false},
		{"?knowledgeBase=false&isPublic=false", nil, false},
	} {
		req := uploadReq(t, "/api/documents"+tt.query, "a.pdf", []byte("x"))
		req.Header.Set("Role", "admin")
		if res, body := do(api, req); res.StatusCode != http.StatusCreated {
			t.Fatalf("%q: %d %s", tt.query, res.StatusCode, body)
		}
		u := uc.upload
		if (u.Description == nil) != (tt.desc == nil) || (u.Description != nil && *u.Description != "") ||
			(u.RecipientID != nil) != tt.recipient || u.KnowledgeBase || u.IsPublic {
			t.Fatalf("%q: %+v", tt.query, u)
		}
	}
}

func TestUploadKeepsRawFileName(t *testing.T) {
	api, uc := setup(t)
	req := uploadReq(t, "/api/documents", `dir/sub\a:b.pdf`, []byte("x"))
	req.Header.Set("Role", "admin")
	if res, body := do(api, req); res.StatusCode != http.StatusCreated {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if uc.upload.FileName != `dir/sub\a:b.pdf` {
		t.Fatalf("file name %q", uc.upload.FileName)
	}
}

func TestUploadErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		detail string
	}{
		{"empty", &domain.InvalidDocumentError{Message: "File must not be empty"}, 400, "File must not be empty"},
		{
			"type", &domain.InvalidDocumentError{Message: "File type not allowed: application/zip"}, 400,
			"File type not allowed: application/zip",
		},
		{"recipient", &domain.NotFoundError{Resource: "User", ID: 3}, 404, "User not found with id: 3"},
		{
			"not aluno", &domain.ForbiddenError{Message: "Document can only be assigned to an aluno"}, 403,
			"Document can only be assigned to an aluno",
		},
		{"duplicate", errors.Join(domain.ErrConflict, errors.New("23505")), 409, problem.IntegrityViolationDetail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api, uc := setup(t)
			uc.err = tt.err
			req := uploadReq(t, "/api/documents", "a.pdf", []byte("x"))
			req.Header.Set("Role", "admin")
			res, body := do(api, req)
			asProblem(t, res, body, tt.status, tt.detail)
		})
	}
}

func TestUploadMissingFile(t *testing.T) {
	api, uc := setup(t)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("other", "x")
	_ = w.Close()
	req := newReq(t, http.MethodPost, "/api/documents", &buf, "admin")
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, body := do(api, req)
	asProblem(t, res, body, http.StatusBadRequest, "Required part 'file' is not present.")
	if uc.uploads != 0 {
		t.Fatal("use case reached")
	}
}

func TestUploadTooLarge(t *testing.T) {
	api, uc := setup(t)
	// Just over the 50 MB file cap, within the 52 MB request cap.
	req := uploadReq(t, "/api/documents", "big.bin", make([]byte, domain.MaxDocumentSize+1))
	req.Header.Set("Role", "admin")
	res, body := do(api, req)
	asProblem(t, res, body, http.StatusRequestEntityTooLarge, "Maximum upload size exceeded")

	// Over the request cap: rejected while reading.
	req = uploadReq(t, "/api/documents", "big.bin", make([]byte, 53<<20))
	req.Header.Set("Role", "admin")
	res, _ = do(api, req)
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("request cap: %d", res.StatusCode)
	}
	if uc.uploads != 0 {
		t.Fatal("use case reached")
	}

	// Exactly 50 MB is accepted.
	req = uploadReq(t, "/api/documents", "ok.bin", make([]byte, domain.MaxDocumentSize))
	req.Header.Set("Role", "admin")
	if res, body := do(api, req); res.StatusCode != http.StatusCreated || len(uc.upload.Content) != domain.MaxDocumentSize {
		t.Fatalf("50 MB: %d %s", res.StatusCode, body)
	}
}

func TestOpenAPIDocumentsDownloads(t *testing.T) {
	api, _ := setup(t)
	op := api.OpenAPI().Paths["/api/documents/{id}/download"].Get
	if op == nil || op.Responses["200"].Content["application/octet-stream"] == nil ||
		op.Responses["200"].Headers["Content-Disposition"] == nil {
		t.Fatalf("download not documented: %+v", op)
	}
	if api.OpenAPI().Paths["/api/documents/public/{id}/download"].Get == nil {
		t.Fatal("public download not documented")
	}
	up := api.OpenAPI().Paths["/api/documents"].Post
	if up == nil || up.RequestBody.Content["multipart/form-data"] == nil {
		t.Fatal("upload not documented as multipart")
	}
}

// ---- helpers ----

func newReq(t *testing.T, method, path string, body io.Reader, role string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, path, body)
	if err != nil {
		t.Fatal(err)
	}
	if role != "" {
		req.Header.Set("Role", role)
	}
	return req
}

func uploadReq(t *testing.T, path, fileName string, content []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%s`, strconv.Quote(fileName)))
	h.Set("Content-Type", "application/octet-stream")
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(content)
	_ = w.Close()
	req := newReq(t, http.MethodPost, path, &buf, "")
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func do(api humatest.TestAPI, req *http.Request) (*http.Response, []byte) {
	rec := httptest.NewRecorder()
	api.Adapter().ServeHTTP(rec, req)
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	return res, body
}
