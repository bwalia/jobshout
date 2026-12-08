package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/jobshout/server/internal/config"
	"github.com/jobshout/server/internal/costengine"
	"github.com/jobshout/server/internal/llm"
	"github.com/jobshout/server/internal/repository"
	"github.com/jobshout/server/internal/usage"
)

// usageKit is the usage-tracking machinery the server shares: the price
// list, the USD→GBP rate, the event tracker and its repository.
type usageKit struct {
	repo    repository.UsageEventRepository
	book    *usage.Book
	fx      *usage.FX
	tracker *usage.Tracker
}

// priceReloadInterval is how often prices added through /pricing reach the
// in-memory book without a restart.
const priceReloadInterval = 5 * time.Minute

// setupUsage seeds the shipped price list, loads every price, starts the
// event tracker, keeps the exchange rate and prices fresh, and prices older
// AI calls recorded before costing existed. Nothing here can stop the server
// from starting: a failure is logged and usage is recorded without cost.
func setupUsage(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config, logger *zap.Logger) *usageKit {
	k := &usageKit{
		repo: repository.NewUsageEventRepository(pool),
		book: usage.NewBook(usage.SeedPrices()),
		fx:   usage.NewFX(cfg.UsageUSDGBPRate),
	}
	if n, err := k.repo.SeedPrices(ctx, usage.SeedPrices()); err != nil {
		logger.Warn("usage: seeding prices failed; using the built-in list", zap.Error(err))
	} else if n > 0 {
		logger.Info("usage: seeded model prices", zap.Int("added", n))
	}
	k.reloadPrices(ctx, logger)

	k.tracker = usage.NewTracker(k.repo, logger)
	usage.SetDefault(k.tracker)

	go k.fx.Refresh(ctx, cfg.UsageFXURL, logger)
	go func() {
		t := time.NewTicker(priceReloadInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				k.reloadPrices(ctx, logger)
			}
		}
	}()
	go k.repriceHistory(ctx, logger)
	return k
}

func (k *usageKit) reloadPrices(ctx context.Context, logger *zap.Logger) {
	prices, err := k.repo.LoadPrices(ctx)
	if err != nil {
		logger.Warn("usage: loading prices failed; keeping the current list", zap.Error(err))
		return
	}
	if len(prices) > 0 {
		k.book.Replace(prices)
	}
}

// repriceHistory gives AI calls recorded before this feature an estimated
// cost at today's prices, a batch at a time, after the server has settled.
func (k *usageKit) repriceHistory(ctx context.Context, logger *zap.Logger) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	total := 0
	for ctx.Err() == nil {
		n, err := k.repo.RepriceHistory(ctx, k.book, k.fx.Rate(), 500)
		if err != nil {
			logger.Warn("usage: pricing older AI calls failed", zap.Error(err))
			return
		}
		total += n
		if n < 500 {
			break
		}
		time.Sleep(time.Second)
	}
	if total > 0 {
		logger.Info("usage: priced older AI calls", zap.Int("calls", total))
	}
}

// costLookup lets the cost engine price from the same list.
func (k *usageKit) costLookup() func(provider, model string) (costengine.PricingEntry, bool) {
	return func(provider, model string) (costengine.PricingEntry, bool) {
		p, ok := k.book.Lookup(nil, provider, model, time.Now())
		if !ok {
			return costengine.PricingEntry{}, false
		}
		if p.SelfHosted {
			return costengine.PricingEntry{}, true
		}
		return costengine.PricingEntry{InputPricePerMToken: p.InputPerM, OutputPricePerMToken: p.OutputPerM}, true
	}
}

// embedderModel is the model an embedder runs, for its usage records.
func embedderModel(e llm.Embedder) string {
	switch v := e.(type) {
	case *llm.OpenAIEmbedder:
		return v.Model
	case *llm.OllamaEmbedder:
		return v.Model
	}
	return ""
}
