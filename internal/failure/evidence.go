package failure

import "strings"

var genericPatterns = []string{
	"process completed with exit code 1", "process completed with exit code 128",
	"the operation was canceled", "strategy configuration was canceled",
}

var timeoutPatterns = []string{
	"maximum execution time of", "exceeded the maximum execution time",
	"exceeded maximum execution time", "max duration", "timed out after",
}

var deterministicPatterns = []string{
	"snapcraft.yaml", "schema validation", "schema error", "failed schema", "no releases found",
	"http 404", "404 not found", "returned 404", "api parse error", "api parsing error",
	"api schema changed", "json parse error", "keyerror", "typeerror", "empty version",
	"version is empty", "unknown plugin", "missing stage-package", "dependency resolution failed",
	"permission denied", "no such file or directory", "command not found", "store rejection",
	"review-tools error", "tests failed", "test failed", "tests have failed",
}

func GenericPatterns() []string { return genericPatterns }

func TimeoutPatterns() []string { return timeoutPatterns }

func ContainsAny(text string, patterns []string) bool {
	for _, pattern := range patterns {
		if strings.Contains(text, pattern) {
			return true
		}
	}
	return false
}

func ContainsGeneric(text string) bool { return ContainsAny(text, genericPatterns) }

func ContainsTimeout(text string) bool { return ContainsAny(text, timeoutPatterns) }

func IsKnownTransientEvidence(evidence []string) bool {
	text := strings.ToLower(strings.Join(evidence, "\n"))
	if ContainsAny(text, []string{"badrequest", "notfound", "ssleoferror", "connectionerror", "connectionreseterror", "remotedisconnected", "chunkedencodingerror", "incompleteread"}) {
		return true
	}
	missing := ContainsAny(text, []string{".snap' does not exist", ".snap\" does not exist", "snap artifact, found 0", "no snap artifact"})
	return missing && (strings.Contains(text, "remote build finished successfully") || (strings.Contains(text, "timed out waiting for build") && strings.Contains(text, "snapcraft remote-build --recover")))
}

func HasNonGenericEvidence(evidence []string) bool {
	for _, line := range evidence {
		lower := strings.ToLower(strings.TrimSpace(line))
		if lower != "" && !ContainsGeneric(lower) {
			return true
		}
	}
	return false
}

func HasDeterministicEvidence(evidence []string) bool {
	text := strings.ToLower(strings.Join(evidence, " "))
	if ContainsAny(text, deterministicPatterns) {
		return true
	}
	return strings.Contains(text, "snapcraftctl set-version") && ContainsAny(text, []string{"failed", "failure", "not called", "never called"})
}

func HasTimeoutEvidence(evidence []string) bool {
	return ContainsTimeout(strings.ToLower(strings.Join(evidence, "\n")))
}
