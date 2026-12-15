package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/ledger"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var errTestFactory = errors.New("test factory stop")

func TestPublisherUsesOnlyExplicitAppToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ordinary-workflow-token")

	for _, args := range [][]string{
		{"state", "bootstrap"},
		{"state", "publish-result", "--phase=scan", "--artifact-id=1", "--payload-digest=sha256:" + strings.Repeat("a", 64), "--operation-id=op-scan", "--producer-run-id=42", "--producer-run-attempt=1"},
	} {
		t.Run(args[1], func(t *testing.T) {
			var got ledger.GitAPIOptions

			deps := workerDependencies{newPublisher: func(options ledger.GitAPIOptions) (*ledger.GitAPI, error) {
				got = options

				return nil, errTestFactory
			}}

			args = append(args, "--controller-repository=owner/controller", "--api-url=https://api.example.test")

			t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "")

			if err := executeWorkerCommand(t, deps, args...); !errors.Is(err, errPublisherToken) || got.Repository != "" {
				t.Fatalf("missing publisher token: %v, %+v", err, got)
			}

			t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "app-installation-token")

			if err := executeWorkerCommand(t, deps, args...); !errors.Is(err, errTestFactory) || got.Token != "app-installation-token" || got.Repository != "owner/controller" || got.BaseURL != "https://api.example.test" {
				t.Fatalf("publisher options: %v, %+v", err, got)
			}
		})
	}
}

func TestPublicationOutputs(t *testing.T) {
	matrix := databranch.Matrix{Include: []databranch.WorkItem{{ID: "op-classify", Repository: "owner/example", Route: "classify"}}}
	receipt := databranch.ResultReceipt{EventID: "evt-scan", CommitSHA: "abc", Outcome: operation.OutcomeCompleted, Accepted: true, Classifications: matrix}
	plan := databranch.MonitorPlan{AlreadyOwned: 1, Deferred: 2, MissingVerdict: 3, CommitSHA: "def", Repairs: databranch.Matrix{Include: []databranch.WorkItem{}}, Effects: databranch.Matrix{Include: []databranch.WorkItem{{ID: "op-effect", Repository: "owner/example", Route: "rerun"}}}}

	decision := databranch.ResultReceipt{EventID: "evt-decide", Outcome: operation.OutcomeApproved, ChildID: "op-apply", Accepted: false, CommitSHA: "ghi", Classifications: plan.Repairs}
	for _, tc := range []struct {
		name    string
		payload any
		outputs string
	}{
		{"scan", receipt, `accepted=true
accepted-outcome=completed
child-id=
classifications={"include":[{"id":"op-classify","repository":"owner/example","route":"classify"}]}
commit-sha=abc
confirmed-event-id=evt-scan
`},
		{"decision", decision, `accepted=false
accepted-outcome=approved
child-id=op-apply
classifications={"include":[]}
commit-sha=ghi
confirmed-event-id=evt-decide
`},
		{"plan", plan, `already-owned=1
commit-sha=def
deferred=2
effects={"include":[{"id":"op-effect","repository":"owner/example","route":"rerun"}]}
missing-verdict=3
repairs={"include":[]}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer

			path := filepath.Join(t.TempDir(), "outputs")
			command := newPublishResultCommand(nil)
			command.SetOut(&stdout)
			t.Setenv("GITHUB_OUTPUT", path)

			var err error

			switch v := tc.payload.(type) {
			case databranch.ResultReceipt:
				err = writeResultReceipt(command, "", v)
			case databranch.MonitorPlan:
				err = writeMonitorPlan(command, "", v)
			}

			if err != nil {
				t.Fatal(err)
			}

			want, err := json.Marshal(tc.payload)
			if err != nil || stdout.String() != string(want)+"\n" {
				t.Fatalf("stdout = %q, %v", &stdout, err)
			}

			if data, err := os.ReadFile(path); err != nil || string(data) != tc.outputs {
				t.Fatalf("Actions outputs = %s, %v", data, err)
			}
		})
	}
}
