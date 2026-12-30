package gpuprice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/jobshout/server/internal/tools"
)

// The only OpsAPI paths this agent can call. None sets a price directly:
// a price changes only when a person approves a proposal.
const (
	analysePath = "/api/v2/shop/admin/market/gpu-prices"
	proposePath = analysePath + "/propose"
	changesPath = "/api/v2/shop/admin/price-changes"
)

const maxResponseBytes = 8 << 20

// Report is one analysis of every GPU, as OpsAPI worked it out. All money is
// pence ex VAT. OpsAPI does the sums; nothing here recalculates them.
type Report struct {
	MarginPct  float64 `json:"margin_pct"`
	MinSources int     `json:"min_sources"`
	Summary    Summary `json:"summary"`
	Items      []Item  `json:"items"`
}

// Summary counts the report's GPUs by what came of them.
type Summary struct {
	Products       int `json:"products"`
	Proposed       int `json:"proposed"`
	Unchanged      int `json:"unchanged"`
	NeedsAttention int `json:"needs_attention"`
	QuoteOnly      int `json:"quote_only"`
}

// Item is one GPU.
type Item struct {
	ProductUUID       string   `json:"product_uuid"`
	SKU               string   `json:"sku"`
	Name              string   `json:"name"`
	PriceMode         string   `json:"price_mode"`
	CurrentPriceMinor int64    `json:"current_price_minor"`
	CostKnown         bool     `json:"cost_known"`
	Outcome           string   `json:"outcome"`
	Reason            string   `json:"reason"`
	MedianMinor       *int64   `json:"median_minor"`
	TargetMinor       *int64   `json:"target_minor"`
	ChangePct         *float64 `json:"change_pct"`
	MarketDiffPct     *float64 `json:"market_diff_pct"`
	SourcesUsed       int      `json:"sources_used"`
	Sources           []Source `json:"sources"`
	Alerts            []Alert  `json:"alerts"`
	Impact            []Impact `json:"impact"`
	ProposalUUID      *string  `json:"proposal_uuid"`
}

// Source is one retailer's price, used or not, and why not.
type Source struct {
	Name           string  `json:"name"`
	URL            string  `json:"url"`
	PriceMinor     *int64  `json:"price_ex_vat_minor"`
	Availability   *string `json:"availability"`
	FetchedAt      *string `json:"fetched_at"`
	Used           bool    `json:"used"`
	ExcludedReason *string `json:"excluded_reason"`
}

// Alert is something about a GPU's market data a person should look at.
type Alert struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Impact is a workstation or server whose price moves with the GPU's.
type Impact struct {
	ProductUUID       string `json:"product_uuid"`
	Name              string `json:"name"`
	FromPriceMinor    int64  `json:"from_price_minor"`
	NewFromPriceMinor int64  `json:"new_from_price_minor"`
	ChangePerGPUMinor int64  `json:"change_per_gpu_minor"`
}

// Change is a proposal and what became of it. OpsAPI also returns what the
// GPU costs us; that is left out on purpose, so it never reaches a browser.
type Change struct {
	UUID          string   `json:"uuid"`
	ProductUUID   string   `json:"product_uuid"`
	ProductName   string   `json:"product_name"`
	ProductSKU    string   `json:"product_sku"`
	OldPriceMinor int64    `json:"old_price_minor"`
	NewPriceMinor int64    `json:"new_price_minor"`
	ChangePct     *float64 `json:"change_pct"`
	Status        string   `json:"status"`
	Reason        *string  `json:"reason"`
	ProposedBy    *string  `json:"proposed_by"`
	DecidedBy     *string  `json:"decided_by"`
	DecidedAt     *string  `json:"decided_at"`
	DecisionNote  *string  `json:"decision_note"`
	CreatedAt     string   `json:"created_at"`
	Details       struct {
		MedianMinor *int64   `json:"median_minor"`
		Sources     []Source `json:"sources"`
		Alerts      []Alert  `json:"alerts"`
		Impact      []Impact `json:"impact"`
	} `json:"details"`
}

// ErrNotConnected means the workspace has no usable OpsAPI integration.
var ErrNotConnected = errors.New("the shop is not connected: add an OpsAPI integration for the shop's workspace, with an API key that has the shop read and update permissions")

// RefusedError is OpsAPI saying no for a reason a person can act on.
type RefusedError struct {
	Status  int
	Code    string
	Message string
}

func (e *RefusedError) Error() string { return e.Message }

// Shop is the workspace's shop in OpsAPI.
type Shop interface {
	Analyse(ctx context.Context, orgID uuid.UUID) (*Report, error)
	Propose(ctx context.Context, orgID uuid.UUID, by string) (*Report, error)
	Changes(ctx context.Context, orgID uuid.UUID, status string, limit int) ([]Change, error)
	Decide(ctx context.Context, orgID uuid.UUID, id uuid.UUID, approve bool, by, note string) (*Change, error)
}

// OpsAPI is Shop over HTTP, with the credentials of the workspace's own
// OpsAPI integration (the one the opsapi tools use).
type OpsAPI struct {
	store tools.IntegrationConfigStore
	http  *http.Client
}

// NewOpsAPI builds an OpsAPI.
func NewOpsAPI(store tools.IntegrationConfigStore) *OpsAPI {
	return &OpsAPI{store: store, http: &http.Client{
		Timeout: 60 * time.Second,
		// The API key must not follow a redirect to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Connected reports whether the workspace has an integration to use.
func (o *OpsAPI) Connected(ctx context.Context, orgID uuid.UUID) bool {
	_, err := tools.ResolveOpsAPIConn(tools.WithOrg(ctx, orgID), o.store)
	return err == nil
}

func (o *OpsAPI) Analyse(ctx context.Context, orgID uuid.UUID) (*Report, error) {
	out := &Report{}
	return out, o.call(ctx, orgID, http.MethodGet, analysePath, nil, nil, out)
}

func (o *OpsAPI) Propose(ctx context.Context, orgID uuid.UUID, by string) (*Report, error) {
	out := &Report{}
	return out, o.call(ctx, orgID, http.MethodPost, proposePath, nil, map[string]string{"proposed_by": by}, out)
}

func (o *OpsAPI) Changes(ctx context.Context, orgID uuid.UUID, status string, limit int) ([]Change, error) {
	q := url.Values{"source": {"market"}, "limit": {strconv.Itoa(limit)}}
	if status != "" {
		q.Set("status", status)
	}
	out := []Change{}
	return out, o.call(ctx, orgID, http.MethodGet, changesPath, q, nil, &out)
}

func (o *OpsAPI) Decide(ctx context.Context, orgID uuid.UUID, id uuid.UUID, approve bool, by, note string) (*Change, error) {
	verb := "reject"
	if approve {
		verb = "approve"
	}
	out := &Change{}
	return out, o.call(ctx, orgID, http.MethodPost, changesPath+"/"+id.String()+"/"+verb, nil,
		map[string]string{"decided_by": by, "note": note}, out)
}

func (o *OpsAPI) call(ctx context.Context, orgID uuid.UUID, method, path string, q url.Values, body, out any) error {
	conn, err := tools.ResolveOpsAPIConn(tools.WithOrg(ctx, orgID), o.store)
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrNotConnected, err)
	}
	u := *conn.BaseURL
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = q.Encode()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+conn.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if conn.NamespaceID != "" {
		req.Header.Set("X-Namespace-Id", conn.NamespaceID)
	}
	if conn.NamespaceSlug != "" {
		req.Header.Set("X-Namespace-Slug", conn.NamespaceSlug)
	}
	resp, err := o.http.Do(req)
	if err != nil {
		return fmt.Errorf("the shop did not answer: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("the shop's answer was cut off: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return errors.New("the shop's answer was too large")
	}
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error any             `json:"error"`
		Code  string          `json:"code"`
	}
	jsonErr := json.Unmarshal(raw, &env)
	if resp.StatusCode/100 != 2 {
		msg, _ := env.Error.(string)
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			msg = "OpsAPI refused the integration's API key: it needs the shop read and update permissions"
		case resp.StatusCode == http.StatusNotFound && env.Code == "":
			msg = "this OpsAPI doesn't have GPU price proposals yet"
		case msg == "":
			msg = fmt.Sprintf("OpsAPI answered with status %d", resp.StatusCode)
		}
		return &RefusedError{Status: resp.StatusCode, Code: env.Code, Message: msg}
	}
	if jsonErr != nil || len(env.Data) == 0 || string(env.Data) == "null" {
		return errors.New("the shop's answer could not be read")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("the shop's answer could not be read: %w", err)
	}
	return nil
}
