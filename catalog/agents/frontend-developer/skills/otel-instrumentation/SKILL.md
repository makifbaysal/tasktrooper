---
name: otel-instrumentation
category: observability
description: Use when a task instruments or upgrades a web app with OpenTelemetry, or adds a page, route or client call to one that already reports - the TaskTrooper convention, recipes for Next.js on Vercel, any browser app with web-vitals, JavaScript errors and session.id, and the app server, and how to verify the data before and after the deploy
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

Add `vcs.ref.head.revision` (the full SHA) when the build knows it. Never put a secret, email, token, form value or query string in any attribute, and name every route by its template. A server reads them from the standard variables, set where the deploy sets environment variables:

```
OTEL_SERVICE_NAME=<component>
OTEL_RESOURCE_ATTRIBUTES=service.version=<sha>,deployment.environment.name=<env>,tasktrooper.component=<path>,tasktrooper.convention.version=1
OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf, OTEL_EXPORTER_OTLP_HEADERS (secret)
```

`service.version` comes from what the deploy already exports (`VERCEL_GIT_COMMIT_SHA`, `GITHUB_SHA` as a build argument, `git rev-parse HEAD` in the build).

## What a web app sends

`browser.web_vital` events with `browser.web_vital.name` and `browser.web_vital.value`, `exception` events with `exception.type`, and browser spans with `session.id`. Optional on the resource: `browser.language`, `browser.mobile`, `browser.platform`, `browser.brands`.

## Recipes

**Next.js, on Vercel or not.** Server: `npm i @vercel/otel @opentelemetry/api @opentelemetry/api-logs@latest-2 @opentelemetry/sdk-logs@latest-2 @opentelemetry/instrumentation@latest-2 @opentelemetry/sdk-trace-base@latest-2`. `@vercel/otel` accepts only the OpenTelemetry 2.x line, so take the `latest-2` tag of every `@opentelemetry/*` package in this app, `api` excepted. In `instrumentation.ts` (in `src/` when the app is there):

```ts
import { registerOTel } from "@vercel/otel";
import type { SpanProcessor } from "@opentelemetry/sdk-trace-base";

// Next.js names its own span attributes by the pre-1.23 conventions.
const currentNames: SpanProcessor = {
  onStart() {},
  onEnd({ attributes: a }) {
    if (a["http.method"] !== undefined) a["http.request.method"] ??= a["http.method"];
    if (a["http.status_code"] !== undefined) a["http.response.status_code"] ??= a["http.status_code"];
    delete a["http.target"];
  },
  forceFlush: async () => {},
  shutdown: async () => {},
};

export function register() {
  const endpoint = process.env.OTEL_EXPORTER_OTLP_ENDPOINT;
  const sha = process.env.VERCEL_GIT_COMMIT_SHA ?? process.env.GIT_SHA;
  registerOTel({
    serviceName: process.env.OTEL_SERVICE_NAME ?? "<component>",
    attributes: {
      ...(sha ? { "service.version": sha } : {}),
      "deployment.environment.name": process.env.DEPLOY_ENV ?? process.env.VERCEL_ENV ?? "development",
      "tasktrooper.component": "<component path>",
      "tasktrooper.convention.version": "1",
    },
    spanProcessors: [currentNames, "auto"],
    instrumentationConfig: {
      fetch: { ignoreUrls: endpoint ? [endpoint] : [] },
    },
  });
}
```

On Vercel `VERCEL_GIT_COMMIT_SHA` and `VERCEL_ENV` are there by default ("Automatically expose system environment variables"); elsewhere the deploy sets `GIT_SHA` and `DEPLOY_ENV`. Set the `OTEL_EXPORTER_OTLP_*` variables per environment in the project's settings. Pass: a server span with `http.route` (`/orders/[id]`), `http.request.method` and `http.response.status_code`; without the name mapping Next.js sends only the old `http.method` and `http.status_code`.

**Any web app (React, Vue, Svelte, Next.js client).** The browser sends to the app's own origin and the server forwards it, so no token is in the bundle and no CORS is needed. Packages: `@opentelemetry/api`, `api-logs`, `sdk-logs`, `sdk-trace-web`, `resources`, `instrumentation`, `instrumentation-fetch`, `exporter-logs-otlp-http`, `exporter-trace-otlp-http` (all `@opentelemetry/`, one line of releases: `@latest-2` in Next.js with `@vercel/otel`) and `web-vitals`. `instrumentation-client.ts` in Next.js; in a Vite app the same file, imported first in `main`, with `import.meta.env.VITE_*` for the build values:

```ts
import { logs } from "@opentelemetry/api-logs";
import { OTLPLogExporter } from "@opentelemetry/exporter-logs-otlp-http";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http";
import { registerInstrumentations } from "@opentelemetry/instrumentation";
import { FetchInstrumentation } from "@opentelemetry/instrumentation-fetch";
import { defaultResource, resourceFromAttributes } from "@opentelemetry/resources";
import { BatchLogRecordProcessor, LoggerProvider } from "@opentelemetry/sdk-logs";
import { BatchSpanProcessor, WebTracerProvider } from "@opentelemetry/sdk-trace-web";
import { onCLS, onINP, onLCP, type Metric } from "web-vitals";

const IDLE_MS = 30 * 60_000;
let memory: { id: string; at: number } | undefined;
function sessionId(): string {
  let s = memory;
  try { s = JSON.parse(sessionStorage.getItem("otel.session") ?? "null") ?? s; } catch {}
  if (!s || Date.now() - s.at > IDLE_MS) s = { id: crypto.randomUUID(), at: Date.now() };
  s.at = Date.now();
  memory = s;
  try { sessionStorage.setItem("otel.session", JSON.stringify(s)); } catch {}
  return s.id;
}

const resource = defaultResource().merge(resourceFromAttributes({
  "service.name": "<component>",
  "service.version": process.env.NEXT_PUBLIC_GIT_SHA,
  "deployment.environment.name": process.env.NEXT_PUBLIC_DEPLOY_ENV,
  "tasktrooper.component": "<component path>",
  "tasktrooper.convention.version": "1",
  "browser.language": navigator.language,
}));
const tracer = new WebTracerProvider({
  resource,
  spanProcessors: [
    { onStart: (s) => void s.setAttribute("session.id", sessionId()), onEnd() {}, forceFlush: async () => {}, shutdown: async () => {} },
    new BatchSpanProcessor(new OTLPTraceExporter({ url: "/api/otel/v1/traces" })),
  ],
});
tracer.register();
registerInstrumentations({ tracerProvider: tracer, instrumentations: [new FetchInstrumentation({ ignoreUrls: [/\/api\/otel\//] })] });
const logProvider = new LoggerProvider({
  resource,
  processors: [new BatchLogRecordProcessor({ exporter: new OTLPLogExporter({ url: "/api/otel/v1/logs" }), scheduledDelayMillis: 500 })],
});
logs.setGlobalLoggerProvider(logProvider);
const logger = logs.getLogger("web");

const vital = (m: Metric) => logger.emit({
  eventName: "browser.web_vital",
  attributes: {
    "browser.web_vital.name": m.name.toLowerCase(), "browser.web_vital.value": m.value, "browser.web_vital.delta": m.delta,
    "browser.web_vital.id": m.id, "browser.web_vital.rating": m.rating, "session.id": sessionId(),
  },
});
onLCP(vital); onINP(vital); onCLS(vital);

const fail = (e: unknown) => logger.emit({
  eventName: "exception", severityNumber: 17, severityText: "ERROR",
  attributes: {
    "exception.type": e instanceof Error ? e.name : typeof e, "exception.message": e instanceof Error ? e.message : "non-Error thrown",
    "exception.stacktrace": e instanceof Error ? e.stack : undefined, "session.id": sessionId(),
  },
});
addEventListener("error", (e) => fail(e.error));
addEventListener("unhandledrejection", (e) => fail(e.reason));
const flush = () => { void tracer.forceFlush(); void logProvider.forceFlush(); };
addEventListener("visibilitychange", () => document.visibilityState === "hidden" && flush());
```

This is the 2.x form; on the 3.x line check the constructors' types. `session.id` goes on spans and log events, never on the resource: the resource lives as long as the page, the session does not. Follow the app's consent rules before writing to session storage.

Build values for Next.js, in `next.config.ts` (public by design: a SHA and an environment name only):

```ts
export default {
  env: {
    NEXT_PUBLIC_GIT_SHA: process.env.VERCEL_GIT_COMMIT_SHA ?? process.env.GIT_SHA ?? "",
    NEXT_PUBLIC_DEPLOY_ENV: process.env.DEPLOY_ENV ?? process.env.VERCEL_ENV ?? "development",
  },
};
```

The forwarding route (Next.js App Router shown; any server does the same: two allowed paths, same origin, bounded body, token added there):

```ts
const MAX = 512 * 1024;
export async function POST(req: Request, { params }: { params: Promise<{ path: string[] }> }) {
  const path = (await params).path.join("/");
  const endpoint = process.env.OTEL_EXPORTER_OTLP_ENDPOINT;
  if (path !== "v1/traces" && path !== "v1/logs") return new Response(null, { status: 404 });
  if (req.headers.get("sec-fetch-site") !== "same-origin") return new Response(null, { status: 403 });
  if (Number(req.headers.get("content-length") ?? MAX + 1) > MAX) return new Response(null, { status: 413 });
  const body = await req.arrayBuffer();
  if (body.byteLength > MAX) return new Response(null, { status: 413 });
  if (!endpoint) return new Response(null, { status: 204 });
  const headers = new Headers({ "content-type": req.headers.get("content-type") ?? "application/json" });
  for (const pair of (process.env.OTEL_EXPORTER_OTLP_HEADERS ?? "").split(",")) {
    const i = pair.indexOf("=");
    if (i > 0) headers.set(pair.slice(0, i).trim(), decodeURIComponent(pair.slice(i + 1).trim()));
  }
  await fetch(`${endpoint.replace(/\/$/, "")}/${path}`, { method: "POST", headers, body }).catch(() => undefined);
  return new Response(null, { status: 204 });
}
```

A public route like this also needs the app's rate limit. A static site with no server: send to a collector that allows the site's origin and needs no secret, as a person's `before_deploy` step. Never put an ingest token with write access to anything else in a bundle.

Pass: `/v1/logs` with `browser.web_vital` (`browser.web_vital.name` is `lcp`, `inp` or `cls`) after the page is hidden, `exception` with `exception.type` after a thrown error, `/v1/traces` with `session.id` after a fetch. `inp` needs a real click.

**Vite / Remix / SvelteKit / Nuxt server side**: the Node.js recipe of the server it runs on: `@opentelemetry/auto-instrumentations-node` loaded with `NODE_OPTIONS=--require @opentelemetry/auto-instrumentations-node/register`.

## Local verification

A receiver that prints which names arrive; it needs only Node and reads JSON and protobuf. Keep it in the task's scratch directory, never in the repository, and stop it by its port.

```js
// otlp.mjs: node otlp.mjs
import http from "node:http"; import zlib from "node:zlib";
const want = [/service\.name/, /service\.version/, /deployment\.environment\.name/, /tasktrooper\.component/, /tasktrooper\.convention\.version/, /browser\.web_vital\.name/, /browser\.web_vital\.value/, /exception\.type/, /session\.id/, /http\.route/];
http.createServer((q, r) => { const c = []; q.on("data", (d) => c.push(d)); q.on("end", () => {
  let b = Buffer.concat(c); if (q.headers["content-encoding"] === "gzip") b = zlib.gunzipSync(b);
  console.log(q.url, want.map((w) => b.toString("latin1").match(w)?.[0] ?? `MISSING ${w.source}`).join(" | ")); r.end();
}); }).listen(4318, "127.0.0.1");
```

Start the component with `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`, open a page in a real browser, click, throw an error from the console, then hide the tab. Passes when:

- The five resource attributes are on the browser's requests and on the server's, with the same `service.name` and SHA.
- `/v1/logs` carries `browser.web_vital.name` and `.value`, and `exception.type`; `/v1/traces` carries `session.id`.
- The built bundle holds no token: search the output directory for its value.
- With the endpoint unset the component still starts and works, and nothing but a log line changes.

A missing name on a request of another kind is normal (a metrics post carries no span attribute). "It compiles" and "the SDK is installed" prove nothing.

## Upgrading from an older version

A card that says upgrade carries both versions. Read what the new version asks (the card's missing and wrong names, and `check_otel_conformance`), change only those names, keep the old name beside the new one for one release when a dashboard reads it, and raise `tasktrooper.convention.version` in the same pull request, last: the data is judged by the version it declares.

## New code in an instrumented component

A new page needs nothing while the client file starts first. A new client of another kind (WebSocket, worker) gets a span; a new error boundary records the error it swallows as an `exception` event, or nothing shows it failed.

## Traps

- A second RUM SDK (Sentry, PostHog, Datadog) counts the same vitals twice: keep one source of vitals.
- The content security policy must allow `connect-src` to the origin that receives it.
- A `service.version` of the wrong build: read the SHA at build time, not at run time in the browser.
- An ad blocker drops paths called `/analytics` or `/rum`.
