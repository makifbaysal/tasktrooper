-- When the process executing the run last said so. NULL: started by a board
-- run, whose heartbeat is task_agent_runs.updated_at, or before this column.
ALTER TABLE session_runs ADD COLUMN IF NOT EXISTS heartbeat_at TIMESTAMPTZ;
