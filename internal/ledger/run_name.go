package ledger

import (
	"strings"

	"github.com/clwsgruk/snapforge/internal/operation"
)

func auditActorForRun(run ActionsRun) string {
	kind, err := kindForWorkflow(run.Workflow)
	if err != nil {
		return run.TriggeringActor
	}

	if kind == operation.KindDecision || kind == operation.KindApply || operatorScan(run) {
		binding, err := operation.ParseRunName(run.DisplayTitle, kind)
		if err == nil {
			return binding.Actor
		}
	}

	return run.TriggeringActor
}

func operatorScan(run ActionsRun) bool {
	return run.Workflow == "monitor.yml" && run.Event == "workflow_dispatch" &&
		run.Actor == operation.OperatorBot && run.ActorID == 363122711 &&
		strings.HasPrefix(run.DisplayTitle, "snapforge:scan:")
}
