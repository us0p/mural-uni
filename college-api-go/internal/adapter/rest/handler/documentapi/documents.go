// Package documentapi exposes the document use cases over HTTP
// (/api/documents*): listing, multipart upload, streamed download, delete.
package documentapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/document"
)

// UseCase is the document use case the handlers drive.
type UseCase interface {
	List(ctx context.Context) ([]domain.Document, error)
	ListPublic(ctx context.Context) ([]domain.Document, error)
	ListMine(ctx context.Context, p domain.Principal) ([]domain.Document, error)
	Upload(ctx context.Context, u document.Upload) (domain.Document, error)
	Download(ctx context.Context, id int, p domain.Principal) (document.Download, error)
	DownloadPublic(ctx context.Context, id int) (document.Download, error)
	Delete(ctx context.Context, id int) error
}

// DocumentDTO is the legacy DocumentResponse. Nullable fields are always
// present (Jackson wrote nulls).
type DocumentDTO struct {
	ID                int     `json:"id" example:"1"`
	UserID            int     `json:"userId" example:"1"`
	Username          string  `json:"username" example:"admin"`
	FileName          string  `json:"fileName" example:"edital.pdf"`
	Description       *string `json:"description"`
	FileSize          int     `json:"fileSize" example:"1024"`
	BucketURL         string  `json:"bucketUrl" example:"3f1c...-..._edital.pdf"`
	KnowledgeBase     bool    `json:"knowledgeBase"`
	IsPublic          bool    `json:"isPublic"`
	RecipientID       *int    `json:"recipientId"`
	RecipientUsername *string `json:"recipientUsername"`
}

func toDTO(d domain.Document) DocumentDTO {
	dto := DocumentDTO{
		ID: d.ID, UserID: d.UserID, Username: d.Username, FileName: d.FileName,
		Description: d.Description, FileSize: d.FileSize, BucketURL: d.BucketURL,
		KnowledgeBase: d.KnowledgeBase, IsPublic: d.IsPublic,
	}
	if d.Recipient != nil {
		id, name := d.Recipient.UserID, d.Recipient.Username
		dto.RecipientID, dto.RecipientUsername = &id, &name
	}
	return dto
}

// maxRequestBytes is Spring's max-request-size (52MB); the file itself is
// capped at domain.MaxDocumentSize.
const maxRequestBytes = 52 << 20

const (
	documentsPath = "/api/documents"
	tag           = "Documents"
)

type listOutput struct {
	Body []DocumentDTO
}

type documentOutput struct {
	Body DocumentDTO
}

type idInput struct {
	ID int `path:"id" doc:"Document id"`
}

type uploadForm struct {
	File huma.FormFile `form:"file" contentType:"application/octet-stream" required:"false" doc:"The file (required, at most 50 MB; checked by the handler for the legacy error message). PDF, Word, Excel, PowerPoint (.pptx), text, PNG or JPEG."`
}

type uploadInput struct {
	Description   string `query:"description" doc:"Optional description"`
	KnowledgeBase bool   `query:"knowledgeBase" default:"false" doc:"Index the document for chat (ignored when recipientId is set)"`
	IsPublic      bool   `query:"isPublic" default:"false" doc:"Listed and downloadable without authentication"`
	RecipientID   int    `query:"recipientId" doc:"Assign the document to this aluno"`
	RawBody       huma.MultipartFormFiles[uploadForm]

	hasDescription bool
	hasRecipient   bool
}

// Resolve records which optional query parameters were sent: Spring passed
// null for a missing description but "" for an empty one.
func (in *uploadInput) Resolve(ctx huma.Context) []error {
	u := ctx.URL()
	q := u.Query()
	_, in.hasDescription = q["description"]
	in.hasRecipient = q.Get("recipientId") != ""
	return nil
}

func listOut(docs []domain.Document, err error) (*listOutput, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	out := make([]DocumentDTO, len(docs))
	for i, d := range docs {
		out[i] = toDTO(d)
	}
	return &listOutput{Body: out}, nil
}

func principal(ctx context.Context) (domain.Principal, error) {
	p, ok := middleware.PrincipalFrom(ctx)
	if !ok {
		return domain.Principal{}, domain.ErrUnauthenticated
	}
	return p, nil
}

// requireStaff reproduces @PreAuthorize("hasAnyAuthority('admin', 'professor')").
func requireStaff(ctx context.Context) (domain.Principal, error) {
	p, err := principal(ctx)
	if err != nil {
		return p, err
	}
	if p.Role != domain.RoleAdmin && p.Role != domain.RoleProfessor {
		return p, domain.ErrForbidden
	}
	return p, nil
}

func downloadResponses() map[string]*huma.Response {
	return map[string]*huma.Response{
		"200": {
			Description: "File contents",
			Headers: map[string]*huma.Param{
				"Content-Disposition": {
					Description: `attachment; filename="=?UTF-8?Q?<name>?="; filename*=UTF-8''<name>`,
					Schema:      &huma.Schema{Type: "string"},
				},
			},
			Content: map[string]*huma.MediaType{
				"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}},
			},
		},
	}
}

// Register adds the /api/documents routes.
func Register(api huma.API, uc UseCase) {
	huma.Register(api, huma.Operation{
		OperationID: "list-documents", Method: http.MethodGet, Path: documentsPath,
		Summary: "List all documents", Description: "Requires admin or professor.",
		Tags: []string{tag}, Security: rest.Secured(), Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *struct{}) (*listOutput, error) {
		if _, err := requireStaff(ctx); err != nil {
			return nil, rest.MapError(err)
		}
		return listOut(uc.List(ctx))
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-my-documents", Method: http.MethodGet, Path: documentsPath + "/mine",
		Summary:     "List documents visible to the authenticated user",
		Description: "Super users see all documents; alunos see only documents assigned to them.",
		Tags:        []string{tag}, Security: rest.Secured(), Errors: []int{http.StatusForbidden},
	}, func(ctx context.Context, _ *struct{}) (*listOutput, error) {
		p, err := principal(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		return listOut(uc.ListMine(ctx, p))
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-public-documents", Method: http.MethodGet, Path: documentsPath + "/public",
		Summary: "List public documents (no authentication required)", Tags: []string{tag},
	}, func(ctx context.Context, _ *struct{}) (*listOutput, error) {
		return listOut(uc.ListPublic(ctx))
	})

	huma.Register(api, huma.Operation{
		OperationID: "download-public-document", Method: http.MethodGet,
		Path:    documentsPath + "/public/{id}/download",
		Summary: "Download a public document (no authentication required)", Tags: []string{tag},
		Responses: downloadResponses(), Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *idInput) (*huma.StreamResponse, error) {
		dl, err := uc.DownloadPublic(ctx, in.ID)
		return stream(ctx, dl, err)
	})

	huma.Register(api, huma.Operation{
		OperationID: "download-document", Method: http.MethodGet, Path: documentsPath + "/{id}/download",
		Summary:     "Download a document",
		Description: "Alunos may download only documents assigned to them.",
		Tags:        []string{tag}, Security: rest.Secured(), Responses: downloadResponses(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *idInput) (*huma.StreamResponse, error) {
		p, err := principal(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		dl, err := uc.Download(ctx, in.ID, p)
		return stream(ctx, dl, err)
	})

	huma.Register(api, huma.Operation{
		OperationID: "upload-document", Method: http.MethodPost, Path: documentsPath,
		Summary: "Upload a document",
		Description: "Requires admin or professor. Stores the file and its metadata. If recipientId is " +
			"provided, the document is assigned to that aluno and the knowledge base flag is forced to false.",
		Tags: []string{tag}, DefaultStatus: http.StatusCreated, Security: rest.Secured(),
		MaxBodyBytes: maxRequestBytes,
		Errors: []int{
			http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound,
			http.StatusConflict, http.StatusRequestEntityTooLarge,
		},
	}, func(ctx context.Context, in *uploadInput) (*documentOutput, error) {
		p, err := requireStaff(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		form := in.RawBody.Data()
		if form.File.File == nil || !form.File.IsSet {
			return nil, huma.Error400BadRequest("Required part 'file' is not present.")
		}
		content, err := readCapped(form.File)
		if err != nil {
			return nil, err
		}
		u := document.Upload{
			UploaderID:    p.UserID,
			FileName:      rawFileName(in.RawBody.Form.File["file"], form.File.Filename),
			Content:       content,
			KnowledgeBase: in.KnowledgeBase,
			IsPublic:      in.IsPublic,
		}
		if in.hasDescription {
			u.Description = &in.Description
		}
		if in.hasRecipient {
			u.RecipientID = &in.RecipientID
		}
		doc, err := uc.Upload(ctx, u)
		if err != nil {
			return nil, mapError(err)
		}
		return &documentOutput{Body: toDTO(doc)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-document", Method: http.MethodDelete, Path: documentsPath + "/{id}",
		Summary: "Delete a document", Description: "Requires admin or professor.",
		Tags: []string{tag}, DefaultStatus: http.StatusNoContent, Security: rest.Secured(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *idInput) (*struct{}, error) {
		if _, err := requireStaff(ctx); err != nil {
			return nil, rest.MapError(err)
		}
		return nil, rest.MapError(uc.Delete(ctx, in.ID))
	})
}

func mapError(err error) error {
	var invalid *domain.InvalidDocumentError
	if errors.As(err, &invalid) {
		return huma.Error400BadRequest(invalid.Message)
	}
	return rest.MapError(err)
}

// readCapped reads the uploaded file, refusing more than MaxDocumentSize
// bytes whatever the declared size.
func readCapped(f huma.FormFile) ([]byte, error) {
	defer func() { _ = f.Close() }()
	tooLarge := huma.Error413RequestEntityTooLarge("Maximum upload size exceeded")
	if f.Size > domain.MaxDocumentSize {
		return nil, tooLarge
	}
	content, err := io.ReadAll(io.LimitReader(f.File, domain.MaxDocumentSize+1))
	if err != nil {
		return nil, err
	}
	if len(content) > domain.MaxDocumentSize {
		return nil, tooLarge
	}
	return content, nil
}

// rawFileName returns the file name exactly as the client sent it (Go's
// multipart reader strips directories, Spring did not; the name is sanitized
// later either way).
func rawFileName(headers []*multipart.FileHeader, fallback string) string {
	if len(headers) != 1 {
		return fallback
	}
	_, params, err := mime.ParseMediaType(headers[0].Header.Get("Content-Disposition"))
	if name, ok := params["filename"]; err == nil && ok {
		return name
	}
	return fallback
}

func stream(reqCtx context.Context, dl document.Download, err error) (*huma.StreamResponse, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer func() { _ = dl.Content.Close() }()
		ctx.SetHeader("Content-Type", "application/octet-stream")
		ctx.SetHeader("Content-Disposition", ContentDisposition(domain.SanitizeFileName(dl.FileName)))
		ctx.SetHeader("Content-Length", strconv.FormatInt(dl.Size, 10))
		ctx.SetStatus(http.StatusOK)
		if _, err := io.Copy(ctx.BodyWriter(), dl.Content); err != nil {
			slog.WarnContext(reqCtx, "document download interrupted", "err", err)
		}
	}}, nil
}
