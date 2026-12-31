package resp

type AssistantSkillsResp struct{ Rules, Fleet []string }

type RunResp struct {
	RunID, State string
	RuleID       int64
	Version      int64
	Events       []RunEvent
	Proposal     *ChangeProposal
	HasMore      bool
}
type RunEvent struct {
	Seq, AtUnix int64
	Kind, Text  string
	Evidence    []int64
}
type ChangeProposal struct {
	ProposalID, Action, Before, After, Impact string
	OwnerID, Port                             int32
	RuleID, ExpiresUnix                       int64
}
