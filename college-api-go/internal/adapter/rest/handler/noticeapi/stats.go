package noticeapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/domain"
)

// StatsGetter is the stats use case.
type StatsGetter interface {
	Get(ctx context.Context) (domain.Stats, error)
}

// StatsDTO keeps the legacy snake_case names; latest_news is omitted when null.
type StatsDTO struct {
	SemesterEventCount int64   `json:"semester_event_count" doc:"Active 'evento' notices created in the last 6 months"`
	JobPostCount       int64   `json:"job_post_count" doc:"Active 'estágio' notices"`
	ConnectedStudents  int64   `json:"connected_students" doc:"Users with the aluno role"`
	LatestNews         *string `json:"latest_news,omitempty" doc:"Title of the newest active notice"`
}

type statsOutput struct {
	Body StatsDTO
}

// RegisterStats adds GET /api/stats (public).
func RegisterStats(api huma.API, uc StatsGetter) {
	huma.Register(api, huma.Operation{
		OperationID: "get-stats",
		Method:      http.MethodGet,
		Path:        "/api/stats",
		Summary:     "Landing page statistics",
		Tags:        []string{"Stats"},
	}, func(ctx context.Context, _ *struct{}) (*statsOutput, error) {
		st, err := uc.Get(ctx)
		if err != nil {
			return nil, rest.MapError(err)
		}
		return &statsOutput{Body: StatsDTO{
			SemesterEventCount: st.SemesterEventCount,
			JobPostCount:       st.JobPostCount,
			ConnectedStudents:  st.ConnectedStudents,
			LatestNews:         st.LatestNews,
		}}, nil
	})
}
