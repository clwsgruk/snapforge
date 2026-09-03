// Package codex constructs invocations of the configured Codex launcher.
package codex

// Command builds a Codex invocation for either a direct installation or the
// mise-managed toolchain used by this repository.
func Command(launcher, model string, arguments ...string) (string, []string) {
	args := append([]string{"exec", "--model", model}, arguments...)
	if launcher == "direct" {
		return "codex", args
	}
	return "mise", append([]string{"exec", "codex", "--", "codex"}, args...)
}
