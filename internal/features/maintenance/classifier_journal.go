package maintenance

import "slices"

// journalAssessment keeps the decision and matching evidence in DBOS while the
// expanded input has one retention owner in state. Legacy journals remain readable;
// analytics retention never edits DBOS execution history behind the engine.
func journalAssessment(assessment classificationAssessment) classificationAssessment {
	assessment.Jobs = slices.Clone(assessment.Jobs)
	for index := range assessment.Jobs {
		job := &assessment.Jobs[index].Job
		job.Lines = nil
		job.Annotations = nil
		job.LineSources = nil
	}

	return assessment
}
