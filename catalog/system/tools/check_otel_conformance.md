---
key: tool.check_otel_conformance
version: "1"
params:
    component: Component name or path, as the project brief lists it.
    environment: Environment whose data to judge (default production).
    repository_id: Repository of the component; omit inside a run bound to one.
---
Judge the telemetry the connected data sources returned in the last hour for a component against the TaskTrooper OpenTelemetry convention. Returns `{status, conformant, version, version_found, outdated, missing, invalid, unknown, attributes, signals, sources}`. `missing`: required names the data proves absent. `invalid`: present with a value the convention refuses (a `service.version` that is not a commit SHA). `unknown`: no source could answer, or nothing arrived that would show it: neither a pass nor a failure, so send traffic or look at the source before changing code. `status` is `conformant`, `nonconformant`, `unknown`, `no_data` (nothing found under the component's name) or `not_applicable` (a library, CLI or infrastructure component). `outdated`: conformant with an older version. Read-only, judged from deployed data: it cannot see code that is not deployed, and an answer is kept for two minutes.
