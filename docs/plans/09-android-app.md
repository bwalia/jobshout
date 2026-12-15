# JobShout Android

Goal: an Android app that does everything the iPhone app does
(`ios/`, plan `08-ios-app.md`), against the same Go API, with no server
logic of its own. iOS is the reference for behaviour, copy and rules. When
the two disagree, fix whichever is wrong in both places, not just one.

## Decisions

1. **Native Kotlin + Jetpack Compose.** It's the same choice iOS made (native SwiftUI, "no
   WebView shell"). Each platform gets its own system integrations: Keystore,
   BiometricPrompt, Custom Tabs, FCM, Material 3. A shared cross-platform layer
   (KMP, Flutter, RN) would mean rewriting a working iOS app, which isn't worth it
   for a UI this size (~4.8k lines of Swift).
2. **`android/` at the repo root**, beside `ios/`. Gradle, version catalog,
   AGP 9, Kotlin 2.5, min SDK 28 (Android 9), target 36.
3. **Two modules, mirroring JobShoutKit.**
   - `:kit`: plain JVM. Environments, wire models, HTTP with bearer + single
     refresh on 401, `SessionManager` (concurrent 401s share one refresh),
     `AuthService`, `PlatformApi`, live events, `LaunchForm`, status vocabulary.
     It's tested with `./gradlew :kit:test`, with no emulator.
   - `:app`: Android only. Keystore token store, Google sign-in in a Custom
     Tab, biometric gate, Compose screens.
4. **One spec, enforced.** iOS generates its client from
   `server/api/openapi.yaml`. Android calls are hand-written (so that
   status fields stay strings and unknown values never break decoding), and
   `OpenApiContractTest` fails if any call is missing from the spec or a public
   call is secured there. With the Go route-drift test, that gives the same
   guarantee: the app can't call a route that doesn't exist.
5. **Same rings, same mapping.** `debug` → int (`com.jobshout.app.dev`),
   `staging` → acc (`.staging`), `release` → prod (`com.jobshout.app`).
   `-Pjobshout.env=local` points a debug build at `start-local.sh` via
   `10.0.2.2:8190`.
6. **Same rules as iOS** (from `ios/README.md`):
   - Tokens live only in the Keystore-encrypted store. They're never logged, and they're
     excluded from backup and device transfer (sessions are device-bound).
   - Live events are hints to refetch. Screens also poll while work is
     moving and always show when data was last loaded ("Updated … · Live").
   - Status fields are strings.
   - Approving asks for the screen lock first.
   - Launch forms come from `/agent-schemas`, with no per-agent code
     (`.claude/rules/agent-modules.md`). A specialist with a web Workspace opens
     `/panel/agents/{id}?tab=workspace` in the browser.
7. **Navigation.** A bottom bar holds at most five tabs (Material). Phase A had
   Home, Agents, Work, Approvals and Me. From the chat PR the tabs are Home,
   Agents, Chat, Work and More, in iPhone order (where Approvals and Me also sit
   under More). More carries the approvals badge, and a notification tap opens
   More → Approvals. The task board opens from Work; Schedules and Freelance sit
   under More. On a tablet (600dp wide and 520dp tall or more) a navigation
   rail shows every section directly, as the iPad tab bar does: Home, Agents,
   Chat, Work, Schedules, Freelance, Approvals (badged) and Me, with no More.
   Content is centred at 840dp at most. A phone on its side keeps the bar.

## Parity matrix (iPhone → Android)

✅ in this PR · 🅱 phase B · 🅲 phase C · 🖥 needs server work first

| iOS | Android |
|---|---|
| Sign in: email/password, register | ✅ |
| Continue with Google (`native=1`, `jobshout://auth/google`) | ✅ Custom Tab + intent filter |
| Sign in with Apple | n/a. Not required on Google Play |
| Device-bound session, refresh rotation, single-flight refresh | ✅ (`SessionManagerTest`) |
| Session ends on rejected refresh → back to sign-in | ✅ |
| Home command centre (running / approvals / review / agents) | ✅ |
| Agents list + search, agent detail, knowledge & skills | ✅ |
| Run agent: schema-driven launch form, project picker, "My work" | ✅ (`LaunchFormTest` = iOS rules) |
| Open specialist workspace on web | ✅ (list checked against iOS by test) |
| New task from an agent | ✅ phase B (board PR): lands in Backlog, opens the task |
| Ask in chat (agent → chat session) | ✅ phase B (chat PR) |
| Chat tab: sessions, SSE-over-POST stream, confirmations | ✅ phase B (chat PR): titles from the server, tool rows hidden, `ChatStreamTest` |
| Work: filters, task detail, runs, output, cost, polling | ✅ (+ link to the approval a run waits on) |
| Task board view | ✅ phase B (board PR): Work → Board; one column per tab, "Move to…" instead of drag (iPhone has no board; this follows Mac) |
| Approvals inbox + badge, detail, approve (biometric) / reject with reason | ✅ |
| Schedules: list, pause/resume, create from preset | ✅ phase B (schedules PR): More → Schedules; plain-words timing, presets checked against the spec and server |
| Freelance: projects, detail, submit bid | ✅ phase B (schedules PR): same fixed catalog and simulated bid as iOS (`FreelanceTest` keeps them in step) |
| Me: profile, signed-in devices, revoke, sign out, sign out everywhere | ✅ |
| Live WebSocket with backoff + foreground resync | ✅ (socket closes in background) |
| Push: token registration + tap → Approvals | ✅ phase C (push PR): approval requests and finished tasks; tap opens Approvals or the task. Needs a Firebase project to switch on (see Push below) |
| Watch app | 🅲 Wear OS, only if there's demand |
| Mac app | n/a (Android has no desktop counterpart; use the web) |
| UI test against a real server (`CoreLoopUITests`) | 🅲 Compose UI test, same walk-through |
| TestFlight / App Store | 🅲 Play internal testing track via fastlane `supply` |

## Server work Android needs

- ✅ **Push (FCM).** `PUT /devices/{id}/push` takes `provider` (`apns` | `fcm`,
  default `apns` so older iPhone builds are unchanged; migration 000100). The
  `push` package wraps the live-events broadcaster: `approval.requested` notifies
  every device in the org, a task moving to done notifies its creator's devices.
  Each provider is a `push.Sender`; FCM (HTTP v1, service account) is built,
  APNs isn't yet, so iPhone tokens are stored but not notified
  (`ios/Brand/TESTFLIGHT.md`).
- **App Links.** `/.well-known/assetlinks.json` on each ring, next to
  `apple-app-site-association`, once the Play signing key exists.
- **Google OAuth.** Nothing to do: the native flow already returns `jobshout://`.

## Phases

**A: foundations + core loop (this PR).** Kit, auth, Home, Agents, Run, Work,
Approvals, Me, CI (`.github/workflows/android.yml`: kit tests, debug and minified
staging builds, lint).

**B: the rest of the iPhone app.** ✅ Chat (OkHttp SSE over POST, the same events
as `ChatStreamClient.swift`: deltas, `tool_call`, `tool_result`,
`confirmation`, `clarify`), "More" navigation, ✅ New task and ✅ the task
board, ✅ Schedules, ✅ Freelance and ✅ the tablet layout. Phase B is complete.

Freelance is a fixed catalog with a simulated bid, as on iOS: the jobshout.com
freelance API trusts identity headers plus an internal token only its web tier
holds, so the apps can't call it. Real gigs and bids need a platform endpoint
that proxies it.

Chat needed one server fix: `chat_sessions` and `chat_messages` only allowed
sources `web`, `telegram` and `api` (migration 000009), so every native
`POST /chat/sessions` returned 500, on iPhone as well. Migration 000099 adds
`ios` and `android`.

**C: ship.** ✅ FCM push and notification taps (Approvals, or the finished task),
Compose UI test of the core loop against int, Play Console app, fastlane
`supply` to the internal track, Play Data safety form (copy the App Store privacy
answers), adaptive icon from `docs/brand/icon-layers/`.

## Push

Off until a Firebase project exists; with no config the app and server run as
before.

1. Create a Firebase project and add three Android apps: `com.jobshout.app.dev`
   (debug), `com.jobshout.app.staging` and `com.jobshout.app`.
2. **App:** pass the config as Gradle properties or environment variables, never
   a committed `google-services.json`:
   `jobshout.fcm.projectId`, `jobshout.fcm.senderId`, `jobshout.fcm.apiKey`,
   `jobshout.fcm.appId.debug|staging|release`
   (or `JOBSHOUT_FCM_PROJECTID`, `JOBSHOUT_FCM_SENDERID`, `JOBSHOUT_FCM_APIKEY`,
   `JOBSHOUT_FCM_APPID_DEBUG|STAGING|RELEASE`). Any missing value builds an
   app with push off.
3. **Server:** a service account with the Firebase Cloud Messaging API role; put
   its key file in Vault at `jobshout/<ring>/push` as `FCM_SERVICE_ACCOUNT_JSON`
   (`jobshout-push`, listed for int), then restart `jobshout-api`. The log says
   `push: FCM enabled`.

Messages are data-only (`title`, `body`, `kind` = `approval` | `task`, and the
id), so the app builds every notification and a tap behaves the same whether
it was open or not. Android 13+ asks for notification permission once, after
sign-in. A token FCM reports as unregistered is cleared from its device.

## Not doing

- Running agent code on the phone, auto-submitting job applications, or showing
  made-up reliability numbers (same as iOS).
- A WebView shell.
- Copying specialist Workspace UIs. They open on the web, as on iOS.

## Debt to watch

- `AgentWebWorkspace` is now hard-coded in iOS, Android **and** web. The right fix
  is a field on `GET /agent-schemas` (`has_workspace: true`) generated from
  `AGENT_CLIENTS`. Until then, `ParityTest.workspaceBuiltinsMatchIos` stops the
  Android copy drifting from iOS.
