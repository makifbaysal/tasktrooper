---
key: observability.enable_brief
version: 2
inputs: [Repository, Component, Path, Role, Environment, Provider, Stack, Goals, Target, OTLPEndpoint, Bound, Unbound, Instrumentation, Version, VersionFound, Status, Outdated, Missing, Invalid]
---
{{if .Outdated}}Upgrade **{{.Component}}** (`{{.Path}}`, {{.Role}}) in {{.Repository}}, environment **{{.Environment}}**, from version {{.VersionFound}} to version {{.Version}} of the TaskTrooper OpenTelemetry convention.{{else}}Instrument **{{.Component}}** (`{{.Path}}`, {{.Role}}) in {{.Repository}}, environment **{{.Environment}}**, with OpenTelemetry, conforming to version {{.Version}} of the TaskTrooper OpenTelemetry convention.{{end}}

- **Goals:** {{join ", " .Goals}}
- **Send telemetry to:** {{if eq .Target "own_cloud"}}the cloud it runs on{{if .Provider}} ({{.Provider}}){{else}} (no cloud environment is bound for {{.Environment}} yet: find out from the deploy configuration where it runs){{end}}{{else if eq .Target "self_hosted"}}a self-hosted Grafana LGTM stack{{else}}the OTLP endpoint `{{.OTLPEndpoint}}`{{end}}
- **Stack:** {{if .Stack}}{{.Stack}}{{else}}not detected, read the manifests{{end}}
- **Instrumentation the code already carries:** {{if .Instrumentation}}{{join ", " .Instrumentation}}{{else}}none detected{{end}}
- **Signals already bound:** {{if .Bound}}{{join ", " .Bound}}{{else}}none{{end}}
- **Golden signals still unbound:** {{if .Unbound}}{{join ", " .Unbound}}{{else}}none{{end}}
{{if .Status}}- **Data arriving now:** {{.Status}}{{if .VersionFound}}, convention version {{.VersionFound}}{{end}}{{if .Missing}}; missing {{join ", " .Missing}}{{end}}{{if .Invalid}}; wrong value {{join ", " .Invalid}}{{end}}
{{end}}
1. Load `otel-instrumentation` with `load_skill` and follow its section for this stack. Read what the code already reports first: extend it, never start a second SDK. Set `tasktrooper.component` to `{{.Path}}` and `tasktrooper.convention.version` to `{{.Version}}`.
2. The endpoint and any token come from environment variables: declare them with `declare_env_vars`. Work outside this repository (a collector, a Grafana stack, a data source to connect) is a person's step: write it in `before_deploy`.
3. Run the skill's verification locally before handing off. The change ships as a pull request a person approves; never merge it.
4. After its release is verified, what {{.Environment}} actually sends is judged: missing attributes bring this card back to you with their names, `check_otel_conformance` shows what arrives, and the card reaches Released only when the data conforms.
