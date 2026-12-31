package service

import (
	"github.com/Mr-LvGJ/stander/pkg/rpc"
)

// ControllerHandlers 是控制面的 action 实现表，必须与 spec.For(spec.OnController) 一一对应
// （启动时与 TestHandlersMatchSpec 中由 rpc.Check 校验）。
func ControllerHandlers() rpc.Handlers {
	return rpc.Handlers{
		"assistant/ListAssistantSkills": rpc.H(listAssistantSkills),
		"assistant/StartRun":            rpc.H(startRun),
		"assistant/GetRun":              rpc.H(getRun),
		"assistant/DecideRun":           rpc.H(decideRun),
		"assistant/CancelRun":           rpc.H(cancelRun),

		"node/ListNodes":                  rpc.H(listNode),
		"node/AddNode":                    rpc.H(addNode),
		"node/EditNode":                   rpc.H(editNode),
		"node/DeleteNode":                 rpc.H(delNode),
		"node/ListNodeChainRelationShips": rpc.H(listNodeChainRelationShips),
		"node/ListNodeExits":              rpc.H(listNodeExits),
		"node/SetNodeExits":               rpc.H(setNodeExits),
		"node/ListNodeGrants":             rpc.H(listNodeGrants),
		"node/SetNodeGrants":              rpc.H(setNodeGrants),
		"node/GetNodePermissions":         rpc.H(getNodePermissions),
		"node/RegisterNode":               rpc.H(registerNode),

		"domain/ListDomains":        rpc.H(listDomains),
		"domain/AddDomain":          rpc.H(addDomain),
		"domain/EditDomain":         rpc.H(editDomain),
		"domain/DeleteDomain":       rpc.H(deleteDomain),
		"domain/ResolveDomain":      rpc.H(resolveDomain),
		"domain/ListDNSRecords":     rpc.H(listDNSRecords),
		"domain/AddDNSRecord":       rpc.H(addDNSRecord),
		"domain/EditDNSRecord":      rpc.H(editDNSRecord),
		"domain/DeleteDNSRecord":    rpc.H(deleteDNSRecord),
		"domain/ListNginxConfigs":   rpc.H(listNginxConfigs),
		"domain/CheckNginxConfig":   rpc.H(checkNginxConfig),
		"domain/PublishNginxConfig": rpc.H(publishNginxConfig),
		"domain/ListRuleDomains":    rpc.H(listRuleDomains),
		"domain/PreviewRuleDomain":  rpc.H(previewRuleDomain),
		"domain/BindRuleDomain":     rpc.H(bindRuleDomain),
		"domain/UnbindRuleDomain":   rpc.H(unbindRuleDomain),

		"chain/ListChains":          rpc.H(listChain),
		"chain/AddChain":            rpc.H(addChain),
		"chain/EditChain":           rpc.H(editChain),
		"chain/DeleteChain":         rpc.H(delChain),
		"chain/ListChainGrants":     rpc.H(listChainGrants),
		"chain/SetChainGrants":      rpc.H(setChainGrants),
		"chain/GetChainPermissions": rpc.H(getChainPermissions),

		"chain-group/ListChainGroups":  rpc.H(listChainGroup),
		"chain-group/AddChainGroup":    rpc.H(addChainGroup),
		"chain-group/DeleteChainGroup": rpc.H(delChainGroup),

		"rule/ListRules":   rpc.H(listRule),
		"rule/AddRule":     rpc.H(addRule),
		"rule/ModifyRule":  rpc.H(modifyRule),
		"rule/DeleteRule":  rpc.H(delRule),
		"rule/TestRule":    rpc.H(testRule),
		"rule/PauseRule":   rpc.H(pauseRule),
		"rule/ResumeRule":  rpc.H(resumeRule),
		"rule/ModifyRules": rpc.H(modifyRules),

		"user/GetUserPlanInfo": rpc.H(getUserPlanInfo),
		"user/ListUsers":       rpc.H(listUsers),
		"user/EditUser":        rpc.H(editUser),

		"plan/ListPlans":     rpc.H(listPlans),
		"plan/AddPlan":       rpc.H(addPlan),
		"plan/EditPlan":      rpc.H(editPlan),
		"plan/DeletePlan":    rpc.H(deletePlan),
		"plan/AssociatePlan": rpc.H(associatePlan),

		"data/ReportNetworkTraffic": rpc.H(reportNetworkTraffic),
		"data/ReportStats":          rpc.H(reportStats),
		"stats/GetTrafficSeries":    rpc.H(getTrafficSeries),
		"stats/ListRuleStats":       rpc.H(listRuleStats),
		"stats/ListNodeStatus":      rpc.H(listNodeStatus),
		"stats/ListNodeTraffic":     rpc.H(listNodeTraffic),
		"stats/GetNodeTraffic":      rpc.H(getNodeTraffic),

		"system/GetVersion": rpc.H(getVersion),
	}
}

// AgentHandlers 是 agent 的 action 实现表，必须与 spec.For(spec.OnAgent) 一一对应。
func AgentHandlers() rpc.Handlers {
	return rpc.Handlers{
		"chain/AddChain":    rpc.H(agentAddChain),
		"chain/DeleteChain": rpc.H(agentDelChain),

		"rule/AddRule":    rpc.H(agentAddRule),
		"rule/ModifyRule": rpc.H(agentModifyRule),
		"rule/DeleteRule": rpc.H(agentDelRule),
		"rule/TestRule":   rpc.H(agentTestRule),
	}
}
