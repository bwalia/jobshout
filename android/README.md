# JobShout Android

Native Kotlin + Jetpack Compose client for the JobShout platform, at parity
with the iPhone app in [`../ios`](../ios). Plan, parity matrix and phases:
[`docs/plans/09-android-app.md`](../docs/plans/09-android-app.md).

```
android/
├── kit/   plain JVM: environments, API + contract, session/refresh, live events, launch form
└── app/   Android: Keystore token store, Google sign-in (Custom Tab), biometric gate, Compose UI
```

## Build and run

Needs JDK 17 and the Android SDK (`local.properties` → `sdk.dir=…`, or
`ANDROID_HOME`). AGP fetches the 37.1 compile SDK the first time.

```sh
cd android
./gradlew :kit:test                 # unit + OpenAPI contract tests, no emulator
./gradlew :app:installDebug         # int, com.jobshout.app.dev
./gradlew :app:installStaging       # acc, minified, debug-signed
./gradlew :app:installDebug -Pjobshout.env=local   # start-local.sh on 10.0.2.2:8190
```

| Build type | Ring | Application id |
|---|---|---|
| debug | int | `com.jobshout.app.dev` |
| staging | acc | `com.jobshout.app.staging` |
| release | prod | `com.jobshout.app` |

On int, **Continue with Google** works out of the box: the server's native
flow (`native=1`) redirects to `jobshout://auth/google?ticket=…`, which
`MainActivity` handles. Email and password work too.

## Rules the code keeps (same as iOS)

- Tokens are AES-GCM encrypted with a non-exportable Keystore key, and kept out of backups and device
  transfer. They never appear in logs.
- Live events are hints to refetch. Screens poll while work is moving and say
  when they last loaded.
- Status fields are strings; unknown values render neutrally.
- Approving asks for the screen lock first.
- Every endpoint the app calls is listed in `kit/.../api/Endpoints.kt`, and
  `OpenApiContractTest` checks each one against `server/api/openapi.yaml`.
  Add new calls there, never inline.
- No per-agent screens: launch forms come from `/agent-schemas`.
