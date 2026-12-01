---
name: otel-instrumentation
category: observability
description: Use when a task instruments or upgrades a data pipeline, job or served model with OpenTelemetry, or adds a step, job or consumer to one that already reports - the TaskTrooper convention, recipes for Python jobs, Airflow, Dagster, Prefect, dbt, Spark and a served model, and how to verify the data before and after the deploy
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

## Recipes

A pipeline reports one span per run and one per step, so a late or failed run is a trace. Every span records its error. Row counts, partitions and table names are attributes; row values never are.

**Python jobs and pipelines**: `opentelemetry-sdk` and `opentelemetry-exporter-otlp`, started in the entry point: `with tracer.start_as_current_span("ingest orders")` around the run and each step. A job exits before the batch is sent: call `provider.shutdown()` in a `finally`. A training run: one span per phase, the loss curve stays in the experiment tracker.

**Airflow**: its own OpenTelemetry support (`[traces] otel_on`, `[metrics] otel_on` and the `OTEL_*` variables) before any code. **Dagster / Prefect**: the Python recipe in a resource or at the flow's entry. **dbt**: a span around the `dbt build` call and, from `run_results.json`, one per failed model.

**Spark**: the Java agent on the driver (`spark.driver.extraJavaOptions=-javaagent:...`); executors only when their calls matter.

**Notebooks**: instrument the job that runs it, not the cells.

**A served model (FastAPI, Flask)**: `opentelemetry-distro`, `opentelemetry-bootstrap -a install` in the image build, run under `opentelemetry-instrument`. Set `OTEL_SEMCONV_STABILITY_OPT_IN=http`: without it Python still sends the old `http.method` and `http.server.duration`.

**A consumer**: a span of kind CONSUMER per message or batch with `messaging.destination.name`, `messaging.operation.name`, `messaging.system`.

## Local verification

A receiver that prints which names arrive; it needs only Node and reads JSON and protobuf. Keep it in the task's scratch directory, never in the repository, and stop it by its port.

```js
// otlp.mjs: node otlp.mjs
import http from "node:http"; import zlib from "node:zlib";
const want = [/service\.name/, /service\.version/, /deployment\.environment\.name/, /tasktrooper\.component/, /tasktrooper\.convention\.version/, /exception\.type/, /messaging\.destination\.name/];
http.createServer((q, r) => { const c = []; q.on("data", (d) => c.push(d)); q.on("end", () => {
  let b = Buffer.concat(c); if (q.headers["content-encoding"] === "gzip") b = zlib.gunzipSync(b);
  console.log(q.url, want.map((w) => b.toString("latin1").match(w)?.[0] ?? `MISSING ${w.source}`).join(" | ")); r.end();
}); }).listen(4318, "127.0.0.1");
```

Start the component with `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`, run the pipeline once on a small input and once on an input that fails. Passes when:

- The five resource attributes are on every request, and `/v1/traces` carries a span for the run and for each step.
- The failed run's span carries the error.
- With the endpoint unset the component still starts and works, and nothing but a log line changes.

A missing name on a request of another kind is normal (a metrics post carries no span attribute). "It compiles" and "the SDK is installed" prove nothing.

## Upgrading from an older version

A card that says upgrade carries both versions. Read what the new version asks (the card's missing and wrong names, and `check_otel_conformance`), change only those names, keep the old name beside the new one for one release when a dashboard reads it, and raise `tasktrooper.convention.version` in the same pull request, last: the data is judged by the version it declares.

## New code in an instrumented component

A new step, job or consumer gets a span, with the error recorded on it.

## Traps

- A worker that is killed sends nothing: the orchestrator's own failure signal still matters.
- High-cardinality attributes (a user id, a file name per row) multiply the cost: put counts there instead.
