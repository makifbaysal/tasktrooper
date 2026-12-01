---
name: otel-instrumentation
category: observability
description: Use when a task instruments or upgrades a mobile app with OpenTelemetry, or adds a screen, job or client call to one that already reports - the TaskTrooper convention, recipes for Flutter, Android, iOS and React Native, with Crashlytics, Sentry or the store for crashes and ANRs, and how to verify the data before and after the deploy
source: open-telemetry/opentelemetry.io docs (CC BY 4.0), adapted
---

# OpenTelemetry instrumentation

Plain OpenTelemetry, no SDK of ours. The console reads the component only when its data follows the convention below (version 1).

## Order of work

1. **Detect.** Read the manifests, the entry point and what already reports. Extend an SDK that is there; never start a second one.
2. **Package and configuration.** Follow this stack's section. Use current package versions from the registry and the repository's lockfile; do not copy a version from memory.
3. **Environment.** The endpoint and token come from environment variables, declared with `declare_env_vars` (the token as a secret). The component must start and work with them unset. A collector, an account or a data source to connect is a person's `before_deploy` step.
4. **Verify locally** with the receiver below, and paste its output into the closing comment.
5. **Pull request.** Hand off as usual. It is never merged by an agent.
6. **After the deploy**, when the card comes back with missing names, run `check_otel_conformance`: fix what is `missing` or `invalid`. `unknown` means no connected source can answer it; say so, do not change code to chase it.

## Resource attributes (every component)

| Attribute | Value |
|---|---|
| `service.name` | the component's name, the same in every release |
| `service.version` | the deployed commit's SHA, 7-40 lowercase hex digits, not the package version |
| `deployment.environment.name` | `production`, `staging`, `preview` or `development` |
| `tasktrooper.component` | the component's path in the repository, `.` for the root |
| `tasktrooper.convention.version` | `1` |

Add `vcs.ref.head.revision` (the full SHA) when the build knows it. Never put a secret, email, token, form value or query string in any attribute, and name every route by its template. A client sets them in code, from build values; a server part reads them from the standard variables, set where the deploy sets environment variables:

```
OTEL_SERVICE_NAME=<component>
OTEL_RESOURCE_ATTRIBUTES=service.version=<sha>,deployment.environment.name=<env>,tasktrooper.component=<path>,tasktrooper.convention.version=1
OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf, OTEL_EXPORTER_OTLP_HEADERS (secret)
```

`service.version` comes from what the deploy already exports (`VERCEL_GIT_COMMIT_SHA`, `GITHUB_SHA` as a build argument, `git rev-parse HEAD` in the build).

## Recipes

Two parts: OpenTelemetry for what the app does, a crash SDK or the store for crashes and ANRs. OpenTelemetry defines no ANR event and no crash-free rate; never invent one.

**Every mobile app** also carries on its resource `os.name` (`iOS`, `Android`), `os.version`, `device.model.identifier` (`iPhone17,1`, `SM-S931B`: the model, never the device's own id or name) and, when known, `device.manufacturer`. Every span carries `session.id`: a random UUID, new after 30 minutes idle and at a cold start, set by a span processor's `onStart`. A bundled token can be read by anyone: send to a collector or a forwarding endpoint that accepts telemetry only, and is rate limited. The endpoint, the SHA and the environment are build values (`--dart-define`, `BuildConfig`, `.xcconfig`).

**Flutter**: the `opentelemetry` package from pub.dev, with `device_info_plus` for the device and OS values. A span per screen (a `NavigatorObserver`), and around each outgoing call in the HTTP client's interceptor.

**Android**: the `io.opentelemetry.android` agent (`opentelemetry-android`), which sets `os.*`, `device.*` and `session.id` itself; add the convention's attributes to its resource. Otherwise `opentelemetry-sdk` with `opentelemetry-exporter-otlp`, OkHttp through `opentelemetry-okhttp-3.0`.

**iOS**: `opentelemetry-swift` (`OpenTelemetrySdk`, `OpenTelemetryProtocolExporterHTTP`, `ResourceExtension` for `os.*` and `device.*`, `URLSessionInstrumentation`). Check that the resource carries `device.model.identifier` as a model, not `x86_64` from the simulator: verify on a device or say it is a simulator.

**React Native**: `@opentelemetry/sdk-trace-base`, `resources` and `exporter-trace-otlp-http`, with `expo-device` or `react-native-device-info` for the device values; batch export flushes when the app goes to the background.

**Crashes and ANRs**: keep the crash SDK the app already has. None: Crashlytics where Firebase is already used, else Sentry (`sentry-cocoa`, `sentry-android`, `sentry_flutter`, `@sentry/react-native`). One SDK, first at launch, release and environment set, debug builds off, dSYMs, R8 mappings and source maps uploaded by the release build with a CI secret. Turn off the crash SDK's own tracing when OpenTelemetry does it. Crash-free users and ANR rate reach the console through a Sentry, Google Play or App Store data source: adding it is a person's step, in `before_deploy`. Crashlytics has no reading API of its own; the store adapters answer for it.
Pass: a crash forced in a release build on a test device appears symbolicated under this version and environment. Say so when no device was available.

## Local verification

A receiver that prints which names arrive; it needs only Node and reads JSON and protobuf. Keep it in the task's scratch directory, never in the repository, and stop it by its port.

```js
// otlp.mjs: node otlp.mjs
import http from "node:http"; import zlib from "node:zlib";
const want = [/service\.name/, /service\.version/, /deployment\.environment\.name/, /tasktrooper\.component/, /tasktrooper\.convention\.version/, /os\.name/, /os\.version/, /device\.model\.identifier/, /session\.id/];
http.createServer((q, r) => { const c = []; q.on("data", (d) => c.push(d)); q.on("end", () => {
  let b = Buffer.concat(c); if (q.headers["content-encoding"] === "gzip") b = zlib.gunzipSync(b);
  console.log(q.url, want.map((w) => b.toString("latin1").match(w)?.[0] ?? `MISSING ${w.source}`).join(" | ")); r.end();
}); }).listen(4318, "127.0.0.1");
```

Start the component with `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318` (`10.0.2.2` from the Android emulator, the computer's address from a device) as the build value, open two screens and make one call. Passes when:

- The five resource attributes and `os.name`, `os.version`, `device.model.identifier` are on every request.
- `/v1/traces` carries `session.id`.
- With the endpoint unset the component still starts and works, and nothing but a log line changes.

A missing name on a request of another kind is normal (a metrics post carries no span attribute). "It compiles" and "the SDK is installed" prove nothing.

## Upgrading from an older version

A card that says upgrade carries both versions. Read what the new version asks (the card's missing and wrong names, and `check_otel_conformance`), change only those names, keep the old name beside the new one for one release when a dashboard reads it, and raise `tasktrooper.convention.version` in the same pull request, last: the data is judged by the version it declares.

## New code in an instrumented component

A new screen is covered by the navigation observer, a new call by the client interceptor. A new background job gets a span; an error it handles is recorded on it.

## Traps

- The store build's version is not the SHA: `service.version` is the SHA, the store version stays with the crash SDK.
- Cleartext to the local receiver is blocked by default: allow it in the debug build only.
- A new SDK changes the privacy manifest and the store's data safety form: name it as a person's step.
- Data arrives only after users install the build; expect the check to wait.
