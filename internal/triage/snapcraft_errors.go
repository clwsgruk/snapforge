package triage

import "strings"

// snapcraftErrorMatch applies a diagnosis only to matching Snapcraft exceptions.
func snapcraftErrorMatch(input Input, kind string, diagnosis Match) Match {
	evidence := snapcraftErrorEvidence(input, kind)
	if len(evidence) == 0 {
		return Match{}
	}

	diagnosis.Matched = true
	diagnosis.Evidence = evidence

	return diagnosis
}

// snapcraftErrorEvidence keeps normalization, exception scope and evidence
// collection identical for the three independent Snapcraft diagnoses.
func snapcraftErrorEvidence(input Input, kind string) []string {
	evidence := []string{}

	for _, line := range diagnosticLines(input) {
		if snapcraftErrorKind(diagnosticText(line)) == kind {
			evidence = appendUnique(evidence, line)
		}
	}

	return evidence
}

// snapcraftErrorKind accepts normalized diagnostics. An empty kind means this is
// not a Snapcraft exception; "unknown" means it is one we cannot diagnose.
func snapcraftErrorKind(line string) string {
	if !strings.HasPrefix(line, "snapcraft internal error:") {
		return ""
	}

	if line == "snapcraft internal error: badrequest()" {
		return "badrequest"
	}

	if line == "snapcraft internal error: servererror()" {
		return "ordinary"
	}

	for _, signature := range []string{
		"ssleoferror(",
		"contentdecodingerror(",
		"chunkedencodingerror(",
		"incompleteread(",
		"connectionreseterror(",
		"remotedisconnected(",
	} {
		if strings.HasPrefix(line, "snapcraft internal error: "+signature) {
			return "ordinary"
		}
	}

	return "unknown"
}
