package operation

var producerWorkflows = map[Kind]string{
	KindScan:     "monitor.yml",
	KindClassify: ClassificationWorkflow,
	KindRepair:   "repair.yml",
	KindDecision: "decision.yml",
	KindApply:    "apply.yml",
	KindSweep:    "sweep.yml",
	KindMeasure:  "measure.yml",
}

// KindForProducerWorkflow reports which kind a workflow can directly produce.
// The automatic-effect workflow is a distinct producer of apply outcomes.
func KindForProducerWorkflow(workflow string) (Kind, bool) {
	if workflow == AutomaticEffectWorkflow {
		return KindApply, true
	}

	for kind, name := range producerWorkflows {
		if name == workflow {
			return kind, true
		}
	}

	return "", false
}

// LookupWorkflow identifies where to discover a run for an operation when no
// run ID is recorded. Reusable apply jobs run within the decision workflow.
func LookupWorkflow(kind Kind) string {
	if kind == KindApply {
		return producerWorkflows[KindDecision]
	}

	return producerWorkflows[kind]
}
