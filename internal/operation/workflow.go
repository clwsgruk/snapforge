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
