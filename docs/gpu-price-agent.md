# GPU Price Agent

Compares the shop's GPU prices with UK retailers every day and suggests new ones. A person approves or rejects each change; nothing else can change a price.

## Who does what

| | |
|---|---|
| workstation-website `shop/market/sync.mjs` | collects retailer prices every 6 hours (already existed) |
| OpsAPI | owns the prices and does the sums; stores suggestions in `shop_price_changes`; applies an approved one |
| JobShout `internal/gpuprice` | runs the check on a schedule, keeps the reports (`gpu_price_runs`), shows them, passes on decisions with the person's email |

## The sum

Median of the usable retailer prices, ex VAT, + 10%, rounded up to a whole pound. No AI. At least two retailers are needed, priced within 7 days.

Not counted: stale or never read pages, unconfirmed price jumps, another model/laptop/refurbished, out of stock, the maker's own list price (nvidia.com), a second page of the same shop, and outliers. The price is kept, with an alert, when too few are left or they disagree by more than 30%. Below cost is blocked. Quote-only products are never priced. A change under 1% is ignored, and a rejected price is not suggested again until the market moves.

The rules are in OpsAPI, `lapis/lib/shop-gpu-price.lua`.

## Switching it on

1. `GPU_PRICE_ORGS`: the workspace ids it is on for, comma separated. Empty (the default) hides it everywhere.
2. In that workspace, an OpsAPI integration with the shop's `namespace_id` and an API key that has the shop `read` and `update` permissions. The first active OpsAPI integration is used.
3. Restart the API: the agent appears. In its Workspace tab, choose **Check every day** (9am).

Anyone who can manage agents sees the tab and can run a check. Approving and rejecting need permission to manage the workspace.

## API

Under `/api/v1/gpu-prices`: `GET /latest`, `GET /runs`, `POST /runs`, `GET /products/{id}/history`, `GET /changes?status=`, `POST /changes/{id}/approve` and `/reject` with `{"note": ""}`.

## Scheduled specialists

`agentmodule.Module.RunScheduled` lets any specialist do its own work when an `agent` schedule fires for it, in place of a prompt.

## Tests

```bash
cd server && PLATFORM_TEST_DATABASE_URL=postgres://… go test ./internal/gpuprice ./internal/scheduler
# against a real OpsAPI (opsapi: KEEP=1 lapis/spec/shop-gpu-price-e2e/run.sh)
GPU_PRICE_LIVE_OPSAPI="http://127.0.0.1:PORT KEY NAMESPACE_ID" go test ./internal/gpuprice -run Live -v
cd web/nextjs && npx playwright test e2e/gpu-prices.spec.ts
```
