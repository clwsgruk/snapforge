package operation

import (
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestRunNameBindingProperties(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		id := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,24}`, true))
		title := "snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=2;request=-"

		binding, err := ParseRunName(title, KindRepair)
		if err != nil {
			ht.Fatalf("ParseRunName(): %v", err)
		}

		if binding.OperationID != id || binding.Subject.Repository != "snapcrafters/example" || binding.Subject.FindingID != "finding-1" || binding.RepairIteration != 2 {
			ht.Fatalf("binding = %+v", binding)
		}

		parent := hegel.Draw(ht, hegel.SampledFrom([]string{"", "op-predecessor"}))
		retry := hegel.Draw(ht, hegel.SampledFrom([]string{"", "op-retry"}))
		request := hegel.Draw(ht, hegel.SampledFrom([]string{"", "req-operator"}))
		binding.Lineage, binding.RequestID = Lineage{ParentOperationID: parent, RetryOf: retry}, request

		formatted, err := RepairRunName(binding)
		if err != nil {
			ht.Fatalf("format repair run name: %v", err)
		}

		roundTrip, err := ParseRunName(formatted, KindRepair)
		if err != nil || roundTrip != binding {
			ht.Fatalf("repair run name parsed as %+v, want %+v, err = %v", roundTrip, binding, err)
		}

		mutation := hegel.Draw(ht, hegel.SampledFrom([]string{
			strings.TrimSuffix(title, ";request=-"),
			title + ";parent=op-evil",
			title + ";finding=finding-2",
			"snapforge:repair:op=" + id + ";finding=finding-1;repo=snapcrafters/example;parent=-;retry=-;iteration=2;request=-",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=99;request=-",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=01;request=-",
			"snapforge:repair:op=" + id + ";repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=+1;request=-",
		}))
		if _, err := ParseRunName(mutation, KindRepair); err == nil {
			ht.Fatalf("reordered or injected run-name %q was accepted", mutation)
		}
	})
}

func TestDispatchRunNamesMatchWorkflowTitles(t *testing.T) {
	subject := Subject{Repository: "snapcrafters/example", FindingID: "finding-1"}

	for _, tc := range []struct {
		name  string
		title func(string, Subject) (string, error)
		want  string
	}{
		{name: "automatic repair", title: AutomaticRepairRunName, want: "snapforge:repair:op=op-test;repo=snapcrafters/example;finding=finding-1;parent=-;retry=-;iteration=0;request=-"},
		{name: "classification", title: ClassificationRunName, want: "snapforge:classify:op=op-test;repo=snapcrafters/example;finding=finding-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			title, err := tc.title("op-test", subject)
			if err != nil || title != tc.want {
				t.Fatalf("dispatch title = %q, %v, want %q", title, err, tc.want)
			}
		})
	}
}
