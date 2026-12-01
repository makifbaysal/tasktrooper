package audience

import "github.com/makifbaysal/tasktrooper/server/internal/domain"

// What a server and the computer that carries its jobs out say to each other.
// The computer's calls are posts under /local-runs, with the job's own token.

const (
	MethodJobOffer = "audience.offer"
	MethodJobStop  = "audience.stop"
	MethodPageRead = "audience.page"

	JobOpClaim  = "audience-claim"
	JobOpAnswer = "audience-answer"
	JobOpFinish = "audience-finish"

	// JobProtocol is what the computer says it speaks when it claims.
	JobProtocol = 1
)

// JobOffer is audience.offer.
type JobOffer struct {
	JobID     string `json:"job_id"`
	TenantID  string `json:"tenant_id"`
	BaseURL   string `json:"base_url"`
	Token     string `json:"token"`
	MemberUID string `json:"member_uid"`
}

// JobStop is audience.stop.
type JobStop struct {
	JobID    string `json:"job_id"`
	TenantID string `json:"tenant_id"`
}

type JobClaimRequest struct {
	Protocol int `json:"protocol"`
}

// JobAnswerRequest is one person's answer, or that the report is next.
type JobAnswerRequest struct {
	Answer       *domain.StudyAnswer     `json:"answer,omitempty"`
	Synthesizing bool                    `json:"synthesizing,omitempty"`
	Usage        []domain.LLMUsageRecord `json:"usage,omitempty"`
}

type JobFinishRequest struct {
	Result JobResult               `json:"result"`
	Usage  []domain.LLMUsageRecord `json:"usage,omitempty"`
}

// PageReadRequest is audience.page: a public page read from the computer.
type PageReadRequest struct {
	URL string `json:"url"`
}

type PageReadResponse struct {
	Text string `json:"text"`
}
