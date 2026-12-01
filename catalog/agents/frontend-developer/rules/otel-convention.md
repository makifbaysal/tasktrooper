---
name: otel-convention
priority: 60
enabled: true
---
In a component that reports with OpenTelemetry, a new endpoint, screen, job or consumer is part of the change only when it reports too: by the TaskTrooper convention's names, with templated routes and no personal data or secret. Load `otel-instrumentation` before adding it, and before any instrumentation task. Never start an SDK in a component that has none unless the task asks for it.
