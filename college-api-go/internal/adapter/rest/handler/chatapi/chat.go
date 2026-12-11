// Package chatapi exposes knowledge-base chat (POST /api/chat) over HTTP.
package chatapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/rest"
	"mural-uni.local/college-api-go/internal/adapter/rest/middleware"
	"mural-uni.local/college-api-go/internal/domain"
)

// UseCase is the chat use case.
type UseCase interface {
	Ask(ctx context.Context, principal *domain.Principal, question string, contextChunks *int) (domain.ChatAnswer, error)
}

// Request is the legacy ChatRequest. Constraints are documented here and
// enforced by the domain, so messages match Spring's ("question: must not be
// blank").
type Request struct {
	Question      string `json:"question" required:"false" doc:"The question; required, not blank, at most 1000 characters" example:"Qual o regulamento?"`
	ContextChunks *int   `json:"contextChunks,omitempty" required:"false" doc:"Maximum chunks to return (1-10, default 5)"`
}

// Source is a document that contributed to the answer (legacy
// ChatResponse.SourceChunk).
type Source struct {
	DocumentID int    `json:"documentId" example:"1"`
	FileName   string `json:"fileName" example:"regulamento.pdf"`
	ChunkIndex int    `json:"chunkIndex" example:"0"`
	IsPublic   bool   `json:"isPublic" example:"true"`
}

// Response is the legacy ChatResponse.
type Response struct {
	Answer  string   `json:"answer"`
	Sources []Source `json:"sources"`
}

type askInput struct {
	Body Request
}

type askOutput struct {
	Body Response
}

// Register adds POST /api/chat. It is public (route_access_rules); signed-in
// callers also see chunks of non-public knowledge-base documents.
func Register(api huma.API, uc UseCase) {
	huma.Register(api, huma.Operation{
		OperationID: "chat", Method: http.MethodPost, Path: "/api/chat",
		Summary: "Ask a question",
		Description: "Embeds the question, retrieves the most similar document chunks from the knowledge base, " +
			"and returns the matching text. Returns a fallback message if no relevant chunks are found. " +
			"Anonymous callers only get chunks of public documents.",
		Tags:   []string{"Chat"},
		Errors: []int{http.StatusBadRequest},
	}, func(ctx context.Context, in *askInput) (*askOutput, error) {
		var principal *domain.Principal
		if p, ok := middleware.PrincipalFrom(ctx); ok {
			principal = &p
		}
		ans, err := uc.Ask(ctx, principal, in.Body.Question, in.Body.ContextChunks)
		if err != nil {
			return nil, rest.MapError(err)
		}
		out := Response{Answer: ans.Answer, Sources: make([]Source, len(ans.Sources))}
		for i, s := range ans.Sources {
			out.Sources[i] = Source{DocumentID: s.DocumentID, FileName: s.FileName, ChunkIndex: s.ChunkIndex, IsPublic: s.IsPublic}
		}
		return &askOutput{Body: out}, nil
	})
}
