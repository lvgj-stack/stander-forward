package req

type StartRunReq struct {
	RequestID, Question, Mode string // 客户端 UUID，最多 1000 字，diagnose、pause、resume 或 fleet
	Skill                     string `json:"Skill,omitempty"`
	RuleID                    int64
}
type GetRunReq struct {
	RunID string
	After int64
}
type DecideRunReq struct {
	RunID, ProposalID, Decision string // approve 或 reject
	Version                     int64
}
type CancelRunReq struct{ RunID string }
