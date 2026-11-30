package architecture_test

import "testing"

func TestDependencyDiagnostic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		source   string
		imported string
		want     string
	}{
		{name: "standard library", source: "features/triage/policy.go", imported: "context"},
		{name: "same feature", source: "features/triage/policy.go", imported: internalImport + "features/triage"},
		{name: "declared orchestration edge", source: "features/collection/assessment.go", imported: internalImport + "features/triage"},
		{name: "reverse orchestration edge", source: "features/triage/policy.go", imported: internalImport + "features/collection", want: "undeclared cross-feature dependency"},
		{name: "unrelated feature", source: "features/collection/repository.go", imported: internalImport + "features/validation", want: "undeclared cross-feature dependency"},
		{name: "shared capability", source: "features/triage/policy.go", imported: internalImport + "harness"},
		{name: "shared importing feature", source: "snapshot/dashboard.go", imported: internalImport + "features/triage", want: "shared packages must not import feature packages"},
		{name: "HTTP composition", source: "httpserver/routes.go", imported: internalImport + "features/dashboard"},
		{name: "feature importing HTTP", source: "features/dashboard/dashboard.go", imported: internalImport + "httpserver", want: "feature packages must not import the HTTP adapter"},
		{name: "GitHub is not feature composition", source: "github/client.go", imported: internalImport + "features/triage", want: "shared packages must not import feature packages"},
		{name: "agent is not feature composition", source: "agent/podman.go", imported: internalImport + "features/remediation", want: "shared packages must not import feature packages"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := dependencyDiagnostic(tc.source, tc.imported); got != tc.want {
				t.Errorf("dependencyDiagnostic(%q, %q) = %q, want %q", tc.source, tc.imported, got, tc.want)
			}
		})
	}
}
