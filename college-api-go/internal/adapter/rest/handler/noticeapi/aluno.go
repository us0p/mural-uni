package noticeapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// AlunoUseCase is the student portal use case. userID is the caller's.
type AlunoUseCase interface {
	Dashboard(ctx context.Context, userID int) (domain.AlunoStats, error)
	Subscriptions(ctx context.Context, userID int) ([]domain.NoticeCategory, error)
	SetSubscriptions(ctx context.Context, userID int, categoryIDs []int) error
	Presences(ctx context.Context, userID int) ([]domain.NoticeWithPresence, error)
	MarkPresence(ctx context.Context, userID, noticeID int) error
	RemovePresence(ctx context.Context, userID, noticeID int) error
}

// AlunoStatsDTO is the dashboard (legacy AlunoStatsResponse).
type AlunoStatsDTO struct {
	EventsAttended int64 `json:"eventsAttended" doc:"Presences marked by the student"`
	DaysOnPlatform int64 `json:"daysOnPlatform" doc:"Whole days since the first login"`
}

// NoticeWithPresenceDTO is an event notice with the caller's attendance.
type NoticeWithPresenceDTO struct {
	Notice   NoticeDTO `json:"notice"`
	Attended bool      `json:"attended"`
}

// SubscriptionRequest replaces the caller's subscriptions.
type SubscriptionRequest struct {
	_           struct{} `json:"-" additionalProperties:"true"`
	CategoryIDs []int    `json:"categoryIds" nullable:"false" doc:"Every category to subscribe to; [] unsubscribes from all"`
}

const (
	alunoPath     = "/api/aluno"
	presencePath  = alunoPath + "/presences/{noticeId}"
	alunoTag      = "Aluno portal"
	alunoDescribe = "Requires the aluno role."
)

type alunoStatsOutput struct {
	Body AlunoStatsDTO
}

type subscriptionsOutput struct {
	Body []CategoryDTO
}

type subscriptionsInput struct {
	Body SubscriptionRequest
}

type presencesOutput struct {
	Body []NoticeWithPresenceDTO
}

type presenceInput struct {
	NoticeID int `path:"noticeId" doc:"Notice id"`
}

// caller returns the authenticated user's id. The access rules already
// restrict these routes to the aluno role.
func caller(ctx context.Context) (int, error) {
	p, ok := middleware.PrincipalFrom(ctx)
	if !ok {
		return 0, rest.MapError(domain.ErrUnauthenticated)
	}
	return p.UserID, nil
}

// RegisterAluno adds the /api/aluno routes.
func RegisterAluno(api huma.API, uc AlunoUseCase) {
	op := func(id, method, path, summary string, status int, errs ...int) huma.Operation {
		return huma.Operation{
			OperationID: id, Method: method, Path: path, Summary: summary, Description: alunoDescribe,
			Tags: []string{alunoTag}, Security: rest.Secured(), DefaultStatus: status,
			Errors: append([]int{http.StatusForbidden}, errs...),
		}
	}

	huma.Register(api, op("get-aluno-dashboard", http.MethodGet, alunoPath+"/dashboard",
		"Get the student's dashboard statistics", 0, http.StatusNotFound),
		func(ctx context.Context, _ *struct{}) (*alunoStatsOutput, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			st, err := uc.Dashboard(ctx, userID)
			if err != nil {
				return nil, rest.MapError(err)
			}
			return &alunoStatsOutput{Body: AlunoStatsDTO{EventsAttended: st.EventsAttended, DaysOnPlatform: st.DaysOnPlatform}}, nil
		})

	huma.Register(api, op("list-aluno-subscriptions", http.MethodGet, alunoPath+"/subscriptions",
		"List the categories the student is subscribed to", 0),
		func(ctx context.Context, _ *struct{}) (*subscriptionsOutput, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			cats, err := uc.Subscriptions(ctx, userID)
			if err != nil {
				return nil, rest.MapError(err)
			}
			out := make([]CategoryDTO, len(cats))
			for i, c := range cats {
				out[i] = toCategoryDTO(c)
			}
			return &subscriptionsOutput{Body: out}, nil
		})

	huma.Register(api, op("set-aluno-subscriptions", http.MethodPut, alunoPath+"/subscriptions",
		"Replace the student's category subscriptions", http.StatusNoContent,
		http.StatusBadRequest, http.StatusNotFound, http.StatusConflict),
		func(ctx context.Context, in *subscriptionsInput) (*struct{}, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			return nil, rest.MapError(uc.SetSubscriptions(ctx, userID, in.Body.CategoryIDs))
		})

	huma.Register(api, op("list-aluno-presences", http.MethodGet, alunoPath+"/presences",
		"List active event notices with the student's attendance", 0),
		func(ctx context.Context, _ *struct{}) (*presencesOutput, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			list, err := uc.Presences(ctx, userID)
			if err != nil {
				return nil, rest.MapError(err)
			}
			out := make([]NoticeWithPresenceDTO, len(list))
			for i := range list {
				out[i] = NoticeWithPresenceDTO{Notice: toNoticeDTO(list[i].Notice), Attended: list[i].Attended}
			}
			return &presencesOutput{Body: out}, nil
		})

	huma.Register(api, op("mark-aluno-presence", http.MethodPost, presencePath,
		"Mark presence at an event notice (idempotent)", http.StatusNoContent, http.StatusNotFound),
		func(ctx context.Context, in *presenceInput) (*struct{}, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			return nil, rest.MapError(uc.MarkPresence(ctx, userID, in.NoticeID))
		})

	huma.Register(api, op("remove-aluno-presence", http.MethodDelete, presencePath,
		"Remove presence at an event notice (idempotent)", http.StatusNoContent),
		func(ctx context.Context, in *presenceInput) (*struct{}, error) {
			userID, err := caller(ctx)
			if err != nil {
				return nil, err
			}
			return nil, rest.MapError(uc.RemovePresence(ctx, userID, in.NoticeID))
		})
}
