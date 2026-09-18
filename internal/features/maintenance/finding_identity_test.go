package maintenance

import "testing"

func TestClassificationIDPreservesHistoricalPolicies(t *testing.T) {
	for _, tc := range []struct {
		policy string
		want   string
	}{
		{policy: "", want: "classification-7cf0074d615cfc16f72cba31991654a7"},
		{policy: "triage-v1", want: "classification-ea3d5f7bdc782a78fced3a7d3ee315d5"},
		{policy: "triage-v14", want: "classification-ba3bdd212f25fdb38dce54daede71afe"},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			if got := classificationID("finding-1", "observation:17", tc.policy, "snapcraft-fetch"); got != tc.want {
				t.Fatalf("classification ID = %s, want persisted value %s", got, tc.want)
			}
		})
	}
}
