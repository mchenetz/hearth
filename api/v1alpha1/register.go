package v1alpha1

func init() {
	SchemeBuilder.Register(
		&Execution{}, &ExecutionList{},
		&TaskGraph{}, &TaskGraphList{},
		&TaskGraphRun{}, &TaskGraphRunList{},
		&Tool{}, &ToolList{},
		&PolicySet{}, &PolicySetList{},
		&RuntimeProfile{}, &RuntimeProfileList{},
		&NodeRuntime{}, &NodeRuntimeList{},
		&Gateway{}, &GatewayList{},
		&Flow{}, &FlowList{},
		&FlowRun{}, &FlowRunList{},
		&AgentSession{}, &AgentSessionList{},
		&ApprovalRequest{}, &ApprovalRequestList{},
		&EventRecord{}, &EventRecordList{},
		&ToolCallAudit{}, &ToolCallAuditList{},
	)
}
