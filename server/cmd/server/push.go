package main

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/model"
	"github.com/jobshout/server/internal/push"
	"github.com/jobshout/server/internal/repository"
)

// newPushNotifier builds the push notifier from the environment. Each
// provider is optional: FCM needs FCM_SERVICE_ACCOUNT_JSON; APNs has no
// sender yet, so iPhone tokens are stored but not notified.
func newPushNotifier(pool *pgxpool.Pool, agents repository.AgentRepository, tasks repository.TaskRepository, logger *zap.Logger) *push.Notifier {
	senders := map[string]push.Sender{}
	fcm, err := push.LoadFCM()
	switch {
	case err != nil:
		logger.Error("push: FCM misconfigured, Android notifications off", zap.Error(err))
	case fcm == nil:
		logger.Info("push: FCM not configured (set FCM_SERVICE_ACCOUNT_JSON); Android notifications off")
	default:
		senders[model.PushProviderFCM] = fcm
		logger.Info("push: FCM enabled", zap.String("project", fcm.ProjectID()))
	}
	return push.NewNotifier(senders, repository.NewPushTargetRepository(pool), push.Lookups{
		AgentName: func(ctx context.Context, id uuid.UUID) string {
			if a, err := agents.FindByID(ctx, id); err == nil && a != nil {
				return a.Name
			}
			return ""
		},
		TaskCreator: func(ctx context.Context, id uuid.UUID) *uuid.UUID {
			if t, err := tasks.FindByID(ctx, id); err == nil && t != nil {
				return t.CreatedBy
			}
			return nil
		},
	}, logger)
}
