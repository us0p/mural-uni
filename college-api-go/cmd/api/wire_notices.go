package main

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"mural-uni.local/college-api-go/internal/adapter/postgres/noticedb"
	"mural-uni.local/college-api-go/internal/adapter/rest/handler/noticeapi"
	"mural-uni.local/college-api-go/internal/usecase/aluno"
	"mural-uni.local/college-api-go/internal/usecase/category"
	"mural-uni.local/college-api-go/internal/usecase/notice"
	"mural-uni.local/college-api-go/internal/usecase/stats"
)

// wireNotices wires notice categories, notices, the aluno portal and stats.
// Owned by the notices module.
func wireNotices(ctx context.Context, a *app) error {
	categoryRepo := noticedb.NewCategoryRepository(a.pool)
	noticeRepo := noticedb.NewNoticeRepository(a.pool)
	subscriptionRepo := noticedb.NewSubscriptionRepository(a.pool)
	users := noticedb.NewUserReader(a.pool)

	// Subscriber emails are sent after commit by a bounded background worker.
	// The workers ignore the shutdown signal; main drains them through
	// a.closers after the HTTP server has stopped accepting requests.
	notifier := notice.NewMailNotifier(context.WithoutCancel(ctx), subscriptionRepo, a.mailer, notice.NotifierOptions{
		FrontendURL: a.cfg.FrontendURL,
	})
	a.closers = append(a.closers, notifier.Close)

	categories := category.NewService(categoryRepo)
	notices := notice.NewService(notice.Deps{
		Notices: noticeRepo, Categories: categoryRepo, Users: users, Tx: a.tx, Notifier: notifier,
	})
	portal := aluno.NewService(aluno.Deps{
		Subscriptions: subscriptionRepo, Presences: noticedb.NewPresenceRepository(a.pool),
		Notices: noticeRepo, Categories: categoryRepo, Users: users, Tx: a.tx,
	})
	statistics := stats.NewService(noticedb.NewStatsRepository(a.pool), nil)
	a.routes = append(a.routes, func(api huma.API) {
		noticeapi.RegisterCategories(api, categories)
		noticeapi.RegisterNotices(api, notices)
		noticeapi.RegisterAluno(api, portal)
		noticeapi.RegisterStats(api, statistics)
	})
	return nil
}
