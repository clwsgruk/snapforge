package remediation

// Registry returns remediation implementations in explicit ownership order.
func Registry(agent AgentRemediator) []Remediator {
	return []Remediator{agent}
}
