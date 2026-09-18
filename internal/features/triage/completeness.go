package triage

// IncompleteReasons exposes acquisition and provenance gaps for analytics without
// changing the legacy-compatible recovery policy. Version-zero evidence may be
// usable by rules but cannot claim verified original line positions.
func IncompleteReasons(job JobEvidence, runComplete bool) []string {
	reasons := []string{}
	if !runComplete {
		reasons = append(reasons, "run-acquisition-incomplete")
	}

	if !job.Complete {
		reasons = append(reasons, "job-acquisition-incomplete")
	}

	if job.ID == "" {
		reasons = append(reasons, "missing-job-identity")
	}

	if job.OmittedDiagnostics {
		reasons = append(reasons, "omitted-diagnostics")
	}

	if job.EvidenceVersion == 0 {
		reasons = append(reasons, "legacy-provenance-unavailable")
	} else if !validSources(job.Lines, job.LineSources, job.EvidenceVersion) {
		reasons = append(reasons, "invalid-evidence-provenance")
	}

	return reasons
}
