# Panel roadmap (P4)

Design notes for the review's P4 items: not yet built. Each note says what
exists today, the data model, the endpoints, where it appears in the UI, and
a rough effort (S ≈ a day, M ≈ 2–4 days, L ≈ a week or more, one person).

The platform rules apply throughout: new specialists register rather than
add platform branches (`.claude/rules/agent-modules.md`), migrations are
replay-safe, and launch fields come from one schema (`GET /agent-schemas`).

---

## 1. Notifications

**Today.** The bell in the top bar (`components/layout/TopBarActions.tsx`)
lists failed runs only, derived from `jobs`. `notification_configs`
(migration 000006) holds outbound channels (Slack, email, webhooks). Nothing
records "something happened that you should see" per user, so there is no
read/unread state and no history.

**Data model.**

```sql
CREATE TABLE IF NOT EXISTS notifications (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  user_id     UUID REFERENCES users(id) ON DELETE CASCADE, -- NULL = everyone in the org
  kind        VARCHAR(40) NOT NULL,   -- run_failed, run_finished, approval_needed, task_stalled, invite_accepted, credits_low
  title       TEXT NOT NULL,
  body        TEXT NOT NULL DEFAULT '',
  href        TEXT NOT NULL DEFAULT '', -- where clicking goes (app route)
  dedupe_key  VARCHAR(160),            -- one per job/approval, so a retried run doesn't stack
  read_at     TIMESTAMPTZ,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (org_id, user_id, dedupe_key)
);
CREATE INDEX IF NOT EXISTS idx_notifications_unread ON notifications(user_id, created_at DESC) WHERE read_at IS NULL;
```

Written by one `notify.Emit(ctx, Notification)` called from places that
already know the event: the jobs service (terminal states), the board-sync
sweeper (stalled), approvals (created), model access (80% / 100% of the
allowance). Emit also fans out to the org's `notification_configs`, so
outbound channels and the bell share one event.

**Endpoints.** `GET /notifications/inbox?unread=1` (paged),
`POST /notifications/inbox/{id}/read`, `POST /notifications/inbox/read-all`.
All three are quiet in the usage tracker (`quietRoutes`), so reading the
inbox isn't counted as activity. The existing `/notifications` routes stay
for channel configuration.

**UI.** The bell gets an unread count and a popover with the last 20
(grouped by today/earlier), with "Mark all read" and a link to a full
`/panel/notifications` list. Failed runs move into it as one kind among
several. Settings → Notifications chooses, per kind, in-app only or in-app
plus a channel.

**Effort.** M (table, emitter, 3 endpoints, popover, settings), plus S per
extra event source.

---

## 2. Approvals inbox

**Today.** `approvals` (migration 000018) and `GET /approvals`,
`POST /approvals/{id}/decide` exist: an agent's tool call can wait for a
human. No web page lists them, so a pending approval only shows up if
someone happens to open that run.

**Data model.** Keep `approvals`; add `title TEXT` (what the agent wants
to do, in words: "Send 40 emails to the Q4 list") and `task_id UUID` so an
approval links to its board task. Both are filled when the approval is
created (the module knows them); old rows fall back to `tool_name`.

**Endpoints.** Existing, plus `?status=pending` filtering and a count:
`GET /approvals/count?status=pending`. Deciding emits a notification to the
person who started the run.

**UI.** "Approvals" in the Work section of the sidebar, with the pending
count badge (like Jobs). `/panel/approvals` has Pending / Decided tabs. Each
row shows the agent, what it wants to do, the input (collapsible JSON with a
readable summary first), Approve / Reject with an optional reason, and a link
to the run. A pending approval also appears on Home under "Needs you", and as
a notification (§1).

**Effort.** M.

---

## 3. Retry / Cancel from Home

**Today.** Board tasks have `POST /tasks/{id}/retry` and `/cancel`
(added with the stalled status in this branch). Jobs have pause/stop/resume
via `POST /jobs/{id}/…`. Home shows recent activity read-only.

**Design.** No new endpoints. Home's "Recent runs" list uses the same
`TaskControls` / job action buttons as the Jobs page, driven by each item's
`actions` array from the server (it already says which actions are
allowed, so Home cannot offer a Retry the server would refuse). Failed and
stalled items sort first under "Needs you". Optimistic update and rollback
reuse `useTaskControls`.

**Effort.** S.

---

## 4. Onboarding checklist

**Today.** A new organisation lands on Home with a model picker and
suggestions. Nothing says what to set up, or tracks it.

**Data model.** Derive, don't store, where possible: each step's "done" is a
query on existing data. Only dismissal is stored, in
`organizations.settings` (the JSONB added in 000097):
`{"onboarding_dismissed_at": "…"}`.

Steps and how each is detected:

| Step | Done when |
|---|---|
| Choose how to pay for models | `model-access` has a subscription or any own key |
| Run your first agent | any row in `jobs` for the org |
| Create a project | any row in `projects` |
| Schedule something | any `scheduled_tasks` row |
| Invite a teammate | more than one member (§5) |
| Connect an integration | any `integrations` row |

**Endpoints.** `GET /onboarding` returns `[{key, title, done, href}]` in a
single query (EXISTS subqueries); dismissal goes through the existing
`PUT /organizations/{id}` with `settings`.

**UI.** A card at the top of Home, "Get set up · 2 of 6", until everything is
done or it's dismissed. Each step links to the page that completes it.
Owners and admins see all steps; members see the ones they can act on.

**Effort.** S–M.

---

## 5. Team members, roles and invites

**Today.** Users belong to one org (`users.org_id`); roles live in
`roles` / `user_roles` with `/rbac` endpoints (create role, assign, remove).
There is no invite flow: a second person can only join by being created
directly. The org handler now checks owner/admin for updates (this branch).

**Data model.**

```sql
CREATE TABLE IF NOT EXISTS org_invites (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
  email       VARCHAR(320) NOT NULL,
  role        VARCHAR(40)  NOT NULL DEFAULT 'member',  -- owner | admin | member | viewer
  token_hash  BYTEA NOT NULL,                          -- sha256 of the emailed token; the token itself is never stored
  invited_by  UUID REFERENCES users(id) ON DELETE SET NULL,
  expires_at  TIMESTAMPTZ NOT NULL,
  accepted_at TIMESTAMPTZ,
  revoked_at  TIMESTAMPTZ,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_org_invites_open ON org_invites(org_id, lower(email))
  WHERE accepted_at IS NULL AND revoked_at IS NULL;
```

**Endpoints.**
- `GET /organizations/{id}/members`: users with their role and last active.
- `PATCH /organizations/{id}/members/{userID}`: change the role.
- `DELETE /organizations/{id}/members/{userID}`: remove the member. Refused for the last owner.
- `POST /organizations/{id}/invites`, `GET …/invites`, `DELETE …/invites/{inviteID}`: create, list and revoke invites.
- `POST /invites/accept` with `{token}`: public. For signed-out users it leads into sign-up with the email prefilled.

All except accept need `PermOrgManage`. The invite email goes out through the
existing mail sender. Rate-limit creation per org.

**UI.** A "Team" section in Settings lists members (role select, remove) and
pending invites (resend, revoke), with an "Invite" dialog for an email and a
role. `/invite/[token]` is the accept page. The four roles map onto the
existing RBAC permissions, so custom roles keep working.

**Effort.** L (security review: token handling, last-owner rule, email
verification on accept).

---

## 6. Workflow and sprint templates

**Today.** Sprints gained three starters in this branch, but they're only
a name and a goal (`SPRINT_TEMPLATES` in `app/(app)/sprints/page.tsx`).
Workflows start empty, and a workflow with no steps can no longer be
activated (this branch).

**Data model.** Templates are code-owned, like agent seeds, so they ship and
version with the agents they use. Each module may register them:
`agentmodule.Module.Templates []Template`, where `Template{Kind: "workflow" |
"sprint", Key, Name, Description, Spec json.RawMessage}`. A workflow
template's steps name agents by builtin (`"builtin": "blog"`), not by id, and
are resolved to the org's agents when it's used. Platform-level templates
(not tied to one agent) live in a small `templates` package registered the
same way. No table is needed; use the registry, as the marketplace
templates do.

**Endpoints.** `GET /templates?kind=workflow`;
`POST /templates/{key}/use` creates the workflow or sprint in the org and
returns it. A template whose agents the org has hidden or lacks is returned
with `missing: ["…"]` and can't be used.

**UI.** "Start from a template" beside New workflow / New sprint, and in
both empty states (Sprints already has the slot). Cards show the steps or
seats and the agents involved.

**Effort.** M.

---

## 7. Mobile audit

**Today.** The shell has a mobile drawer and Ask AI has a bottom sheet
(tested in `ask-ai.spec.ts`). Nothing else was checked below 768px in this
review.

**Method.** Run a Playwright project at 390×844 and 768×1024 over every
sidebar destination using the shared fixtures (as `sidebar.spec.ts` does).
On each page, assert three things:
- No horizontal page scroll (`scrollWidth <= innerWidth`).
- The h1 and primary action are visible without scrolling.
- Tap targets are at least 40px.

Screenshots go into the report for a human pass.

**Known suspects.**
- The board's fixed 288px columns: switch to one column with a status picker under `sm`.
- The usage charts' fixed heights.
- The org chart canvas, where pinch zoom and pan need checking.
- Wide tables on Jobs and Usage → Activity: these should become card lists under `sm`.
- The top bar, where New and Run a task should collapse into one "+" menu.

**Effort.** S for the audit spec and report, then S–M per page fixed.

---

## Suggested order

1. Retry/Cancel from Home (S): uses what exists now.
2. Approvals inbox (M): the data exists and nobody can see it.
3. Notifications (M): approvals and stalled tasks need somewhere to surface.
4. Onboarding checklist (S–M).
5. Mobile audit (S) and its fixes.
6. Templates (M).
7. Team & invites (L): the largest, with a security review.
