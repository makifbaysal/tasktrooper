package boardruns

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/makifbaysal/tasktrooper/server/internal/application/localrun"
)

// What was read before a write ended is not kept after it.
func TestAReadAWriteOvertookIsNotKept(t *testing.T) {
	s, f, run := cloudService(t, func(string, string, int) (string, any) {
		return "ok", localrun.ToolResponse{Content: `{"status":"running"}`}
	})
	ses := newSession(s, run("t"), localrun.Claim{})
	gen := ses.generation()
	ses.forget()
	ses.keep(gen, func() { ses.pipeline = pipelineRead{key: "k", checks: "c", until: time.Now().Add(time.Hour)} })
	require.Empty(t, ses.pipeline.key)

	ses.callTool(context.Background(), "get_pipeline_status", `{"task_id":"x"}`)
	ses.callTool(context.Background(), "get_pipeline_status", `{"task_id":"x"}`)
	require.Equal(t, 1, f.count("tool"))
	require.Empty(t, ses.pipeline.key, "no checks were seen")
}

func TestAnEndedPipelineIsKeptNoLongerThanARunningOne(t *testing.T) {
	require.LessOrEqual(t, pipelineTTL, 5*time.Minute)
	require.True(t, hasPipeline(`{"status":"success"}`))
	require.False(t, hasPipeline(`{"message":"no pipeline for this task"}`))
}
