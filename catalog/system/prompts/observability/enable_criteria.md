---
key: observability.enable_criteria
version: 1
inputs: []
---
- The OpenTelemetry SDK starts before any other code and every resource carries `service.name`, `service.version` (the commit SHA), `deployment.environment.name`, `tasktrooper.component` and `tasktrooper.convention.version`
- The skill's verification for this stack was run against a local OTLP receiver and its output, showing the required attributes and signals of the component's type, is in the closing comment
- The endpoint and token are read from environment variables declared with `declare_env_vars`, no secret is in the code or in a browser or app bundle, and the app starts and works with them unset
- No attribute or span name the change adds carries an email, token, form value, query string or raw path, and routes are templates
