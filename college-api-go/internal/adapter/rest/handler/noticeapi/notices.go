package noticeapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// NoticeUseCase is the notice use case.
type NoticeUseCase interface {
	List(ctx context.Context, search string, page, size int) (domain.NoticePage, error)
	Get(ctx context.Context, id int) (domain.Notice, error)
	Create(ctx context.Context, actor domain.Principal, d domain.NoticeDraft) (domain.Notice, error)
	Update(ctx context.Context, actor domain.Principal, id int, d domain.NoticeDraft) (domain.Notice, error)
	Delete(ctx context.Context, actor domain.Principal, id int) error
}

// NoticeDTO is the JSON shape of a notice (legacy NoticeResponse). Null
// fields are sent as null. Timestamps are UTC ISO-8601, as Jackson wrote
// OffsetDateTime values.
type NoticeDTO struct {
	ID              int        `json:"id" example:"1"`
	UserID          int        `json:"userId" example:"1"`
	Username        string     `json:"username" example:"prof.silva"`
	Title           string     `json:"title" example:"Semana acadêmica"`
	MarkdownContent string     `json:"markdownContent" example:"# Programação"`
	CoverImgURL     *string    `json:"coverImgUrl"`
	CategoryID      int        `json:"categoryId" example:"2"`
	CategoryName    string     `json:"categoryName" example:"evento"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	DeletedAt       *time.Time `json:"deletedAt" doc:"Set when the notice was soft-deleted"`
}

// NoticePageDTO is the paged list envelope (legacy NoticePageResponse).
type NoticePageDTO struct {
	Content       []NoticeDTO `json:"content"`
	Page          int         `json:"page"`
	Size          int         `json:"size"`
	TotalElements int64       `json:"totalElements"`
	TotalPages    int         `json:"totalPages"`
}

// NoticeRequest is the create/update body (legacy NoticeRequest and
// NoticeUpdateRequest). Fields are optional and nullable in the schema so the
// domain reports violations with the legacy messages; unknown fields are
// ignored as Jackson did.
type NoticeRequest struct {
	_               struct{} `json:"-" additionalProperties:"true"`
	Title           *string  `json:"title" required:"false" nullable:"true" doc:"Required, at most 200 characters"`
	MarkdownContent *string  `json:"markdownContent" required:"false" nullable:"true" doc:"Required, at most 50000 characters"`
	CategoryID      *int     `json:"categoryId" required:"false" nullable:"true" doc:"Required, an existing category id"`
	CoverImgURL     *string  `json:"coverImgUrl" required:"false" nullable:"true"`
}

func (r NoticeRequest) draft() domain.NoticeDraft {
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	return domain.NoticeDraft{
		Title: deref(r.Title), MarkdownContent: deref(r.MarkdownContent),
		CategoryID: r.CategoryID, CoverImgURL: r.CoverImgURL,
	}
}

const (
	noticesPath = "/api/notices"
	noticePath  = noticesPath + "/{id}"
	noticesTag  = "Notices"
)

type noticeListInput struct {
	SearchParam string `query:"search_param" maxLength:"200" doc:"Case-insensitive match on title, category name or author username"`
	Page        int    `query:"page" default:"0" doc:"Zero-based page index"`
	Size        int    `query:"size" default:"10" maximum:"100" doc:"Page size (1-100)"`
}

type noticeIDInput struct {
	ID int `path:"id" doc:"Notice id"`
}

type noticeCreateInput struct {
	Body NoticeRequest
}

type noticeUpdateInput struct {
	ID   int `path:"id" doc:"Notice id"`
	Body NoticeRequest
}

type noticeOutput struct {
	Body NoticeDTO
}

type noticePageOutput struct {
	Body NoticePageDTO
}

func toNoticeDTO(n domain.Notice) NoticeDTO {
	dto := NoticeDTO{
		ID: n.ID, UserID: n.UserID, Username: n.Username, Title: n.Title,
		MarkdownContent: n.MarkdownContent, CoverImgURL: n.CoverImgURL,
		CategoryID: n.Category.ID, CategoryName: n.Category.Name,
		CreatedAt: n.CreatedAt.UTC(), UpdatedAt: n.UpdatedAt.UTC(),
	}
	if n.DeletedAt != nil {
		d := n.DeletedAt.UTC()
		dto.DeletedAt = &d
	}
	return dto
}

func noticeOut(n domain.Notice, err error) (*noticeOutput, error) {
	if err != nil {
		return nil, rest.MapError(err)
	}
	return &noticeOutput{Body: toNoticeDTO(n)}, nil
}

// actor returns the caller; an anonymous caller is a zero principal, which
// the use case rejects.
func actor(ctx context.Context) domain.Principal {
	p, _ := middleware.PrincipalFrom(ctx)
	return p
}

// RegisterNotices adds the /api/notices routes. Reads are public; writes
// require admin or professor (access rules plus the legacy @PreAuthorize).
func RegisterNotices(api huma.API, uc NoticeUseCase) {
	huma.Register(api, huma.Operation{
		OperationID: "list-notices", Method: http.MethodGet, Path: noticesPath,
		Summary:     "List active notices with optional search and pagination",
		Description: "Newest first. Soft-deleted notices are excluded.",
		Tags:        []string{noticesTag}, Errors: []int{http.StatusBadRequest},
	}, func(ctx context.Context, in *noticeListInput) (*noticePageOutput, error) {
		// Spring's PageRequest.of rejected these with IllegalArgumentException → 400.
		if in.Page < 0 {
			return nil, huma.Error400BadRequest("Page index must not be less than zero")
		}
		if in.Size < 1 {
			return nil, huma.Error400BadRequest("Page size must not be less than one")
		}
		p, err := uc.List(ctx, in.SearchParam, in.Page, in.Size)
		if err != nil {
			return nil, rest.MapError(err)
		}
		content := make([]NoticeDTO, len(p.Content))
		for i := range p.Content {
			content[i] = toNoticeDTO(p.Content[i])
		}
		return &noticePageOutput{Body: NoticePageDTO{
			Content: content, Page: p.Page, Size: p.Size,
			TotalElements: p.TotalElements, TotalPages: p.TotalPages,
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-notice", Method: http.MethodGet, Path: noticePath,
		Summary: "Get a notice by ID", Description: "Soft-deleted notices are returned too.",
		Tags: []string{noticesTag}, Errors: []int{http.StatusNotFound},
	}, func(ctx context.Context, in *noticeIDInput) (*noticeOutput, error) {
		return noticeOut(uc.Get(ctx, in.ID))
	})

	huma.Register(api, huma.Operation{
		OperationID: "create-notice", Method: http.MethodPost, Path: noticesPath,
		Summary:     "Create a notice",
		Description: "Requires admin or professor. Subscribers of the category are emailed in the background.",
		Tags:        []string{noticesTag}, DefaultStatus: http.StatusCreated, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *noticeCreateInput) (*noticeOutput, error) {
		return noticeOut(uc.Create(ctx, actor(ctx), in.Body.draft()))
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-notice", Method: http.MethodPut, Path: noticePath,
		Summary: "Update a notice's content", Description: "Requires admin or professor.",
		Tags: []string{noticesTag}, Security: rest.Secured(),
		Errors: []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *noticeUpdateInput) (*noticeOutput, error) {
		return noticeOut(uc.Update(ctx, actor(ctx), in.ID, in.Body.draft()))
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-notice", Method: http.MethodDelete, Path: noticePath,
		Summary: "Soft-delete a notice", Description: "Requires admin or professor.",
		Tags: []string{noticesTag}, DefaultStatus: http.StatusNoContent, Security: rest.Secured(),
		Errors: []int{http.StatusForbidden, http.StatusNotFound},
	}, func(ctx context.Context, in *noticeIDInput) (*struct{}, error) {
		return nil, rest.MapError(uc.Delete(ctx, actor(ctx), in.ID))
	})
}
