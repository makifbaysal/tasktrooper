---
title: OpenTelemetry convention
description: What a component's telemetry must carry for the Operations console to read it, and how TaskTrooper checks it.
---

A component reports with plain OpenTelemetry. There is no TaskTrooper SDK: the
code uses the official OpenTelemetry packages and the data goes to any OTLP
backend. This page is **version 1** of the names the console reads. The
machine-readable copy is `catalog/observability/conventions/v1.yaml`.

Names are [OpenTelemetry semantic conventions](https://opentelemetry.io/docs/specs/semconv/)
(checked against v1.45.0). Only the two `tasktrooper.*` attributes are ours.

## Resource attributes

| Attribute | Components | Level | Value |
|---|---|---|---|
| `service.name` | all | required | Stable across deploys |
| `service.version` | all | required | The commit SHA, 7 to 40 lowercase hex digits |
| `deployment.environment.name` | all | required | `production`, `staging`, `preview` or `development` (short forms such as `prod` are read too) |
| `tasktrooper.component` | all | required | The component's path in the repository as the project map shows it, `.` for the root |
| `tasktrooper.convention.version` | all | required | `1` |
| `vcs.ref.head.revision` | all | optional | The full commit SHA |
| `vcs.repository.url.full`, `service.namespace` | all | optional | |
| `browser.platform`, `browser.mobile`, `browser.language`, `browser.brands` | frontend | optional | From the browser |
| `os.name`, `os.version` | mobile | required | Optional on desktop and game |
| `device.model.identifier` | mobile | required | |
| `device.manufacturer` | mobile | optional | |

The older `deployment.environment` may be sent beside
`deployment.environment.name` for backends that still group by it; it does not
replace it.

## Span attributes and signals

| What | Components | Level | Any one of |
|---|---|---|---|
| `session.id` | frontend (browser spans), mobile | required | On spans or log events, never on the resource or a metric |
| Requests served | backend | required | Metric `http.server.request.duration`, or server spans, with `http.request.method`, `http.route`, `http.response.status_code` |
| Consumed messages | worker | optional | Consumer spans with `messaging.destination.name`, `messaging.operation.name` |
| Work done | worker, data, game, desktop, mobile | required | Any span |
| Web vitals | frontend | required | `browser.web_vital` events with `browser.web_vital.name` (`lcp`, `inp`, `cls`) and `browser.web_vital.value` |
| JavaScript errors | frontend | optional | Exception events with `exception.type` |
| Crashes | mobile, desktop, game | optional | A crash source bound in the console (Crashlytics through the store, Sentry, Play vitals, App Store), or `app.crash` events |
| ANRs | mobile | optional | `mobile.anr_rate` bound to Play vitals; OpenTelemetry defines no ANR event |

`http.route` is the template (`/orders/{id}`), never the raw path. No email,
token, form value or full URL goes in any attribute.

## What feeds which card

| Console card | Reads |
|---|---|
| Golden signals | `service.name`, `deployment.environment.name`, `http.route`, `http.response.status_code`; on a frontend, the web vitals events |
| Endpoints | `service.name`, `http.request.method`, `http.route`, `http.response.status_code` |
| Queues | `service.name`, `messaging.destination.name` (backlog comes from the broker) |
| Traces | `service.name`, `deployment.environment.name` |
| Logs | `service.name`, `deployment.environment.name` |
| Errors | `service.name`, `exception.type` |
| Web | `service.name`, `browser.web_vital.name`, `browser.web_vital.value`, `session.id` |
| Mobile | `os.name`, `os.version`, `device.model.identifier`, `session.id`; crash and ANR rates from the bound source |
| Deploy impact | `service.version`, `deployment.environment.name` |
| Observability readiness | `tasktrooper.convention.version`, `tasktrooper.component` |

## The check

The readiness card on a component's Operations page reads the connected
[data sources](data-sources.md) and judges what they actually return. A name
the data proves absent is **missing**; a name no source can answer is
**unknown**, and counts as neither a pass nor a failure.

| Source | Answers |
|---|---|
| Prometheus, Google Cloud Monitoring | Resource attributes from `target_info` (unknown when the source has none), the request metric and its labels |
| Tempo, TaskTrooper Telemetry | Resource and span attributes of recent traces |
| Loki, Elasticsearch, TaskTrooper Telemetry logs | Events and attributes that are present; an absent one stays unknown |
| Every other kind | Nothing; its attributes stay unknown |

Only a source holding data whose `service.name` names the component is read.
When the data conforms, its golden signals, logs and traces are bound on their
own; a binding you confirmed or a suggestion you dismissed is never replaced.
When it does not, the card names the missing attribute and nothing is bound.

**Enable observability** opens a task for the component's own developer agent.
The work arrives as a pull request you approve. After its release is verified,
the task reaches Released only if the check passes: missing attributes send it
back to the developer, and an unknown result waits in Done for you.

## Versions

Every version has its own file and a published one does not change. Data is
judged by the version it declares, so a component on an older version still
conforms and is shown as outdated; **Enable observability** then opens the
upgrade as a pull request.
