package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
)

// FX holds the USD→GBP rate. Every priced call stores the rate it was
// converted at, so a later rate never changes recorded history.
type FX struct {
	bits    atomic.Uint64
	updated atomic.Int64
}

// NewFX returns an FX at rate (USD_GBP_RATE).
func NewFX(rate float64) *FX {
	x := &FX{}
	x.Set(rate)
	return x
}

// Set changes the rate; a non-positive rate is ignored.
func (x *FX) Set(rate float64) {
	if x == nil || rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return
	}
	x.bits.Store(math.Float64bits(rate))
	x.updated.Store(time.Now().Unix())
}

// Rate is GBP per USD.
func (x *FX) Rate() float64 {
	if x == nil {
		return 0
	}
	return math.Float64frombits(x.bits.Load())
}

// UpdatedAt is when the rate last changed.
func (x *FX) UpdatedAt() time.Time {
	if x == nil {
		return time.Time{}
	}
	return time.Unix(x.updated.Load(), 0).UTC()
}

// Refresh keeps the rate current from url (a Frankfurter-style endpoint
// answering {"rates":{"GBP":0.79}}) once a day until ctx ends. Only the
// currency pair is sent. A failure keeps the last good rate.
func (x *FX) Refresh(ctx context.Context, url string, logger *zap.Logger) {
	if url == "" {
		return
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	client := &http.Client{Timeout: 10 * time.Second}
	fetch := func() {
		rate, err := fetchRate(ctx, client, url)
		if err != nil {
			logger.Warn("usage: USD→GBP rate refresh failed; keeping the last rate",
				zap.Float64("rate", x.Rate()), zap.Error(err))
			return
		}
		x.Set(rate)
		logger.Info("usage: USD→GBP rate refreshed", zap.Float64("rate", rate))
	}
	fetch()
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fetch()
		}
	}
}

func fetchRate(ctx context.Context, client *http.Client, url string) (float64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("status %d", resp.StatusCode)
	}
	var body struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, err
	}
	rate := body.Rates["GBP"]
	if rate <= 0 {
		return 0, fmt.Errorf("no GBP rate in reply")
	}
	return rate, nil
}
