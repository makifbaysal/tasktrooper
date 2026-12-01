-- Board tasks whose job is instrumenting a component environment: one is moved
-- to released only once its data conforms to the OpenTelemetry convention.
CREATE TABLE IF NOT EXISTS observability_instrumentation_tasks (
    task_id      UUID PRIMARY KEY REFERENCES board_tasks(id) ON DELETE CASCADE,
    component_id UUID NOT NULL REFERENCES project_components(id) ON DELETE CASCADE,
    environment  TEXT NOT NULL CHECK (environment IN ('production', 'staging', 'preview', 'development')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
