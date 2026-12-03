// One-time payload generator. Reads a fetched Git tree, writes one Git Data API
// create-tree request on stdout and cannot publish commits or execute actions.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/notification"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	baseline     = "68166f47c9ed9d14b396be0149ea877b6ea74e7a"
	recovery     = "88d575593d79c36618399972d2940ee5173364ce"
	reservation  = "a49aa3a12fd8f2c39cbacc0a06b2eea32f2dd42d"
	priorRun     = int64(47150097848)
	fyiOperation = "op-auto-apply-260dda77c8b1b4f17dbe8162db54906a"
	fyiRepo      = "snapcrafters/luanti"
	fyiPath      = "repos/" + fyiRepo + "/issues/67"
	repository   = "clwsgruk/snapforge"
)

type entry struct {
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func require(condition bool, reason string) {
	if !condition {
		panic(reason)
	}
}

func git(args ...string) []byte       { return must(exec.Command("git", args...).Output()) }
func file(commit, path string) []byte { return git("show", commit+":"+path) }
func object(commit, path string) string {
	return strings.TrimSpace(string(git("rev-parse", "--verify", commit+":"+path)))
}
func output(path string, v any) entry {
	return entry{Path: path, Mode: "100644", Type: "blob", Content: string(must(databranch.EncodeRecord(v)))}
}

func fyiMode() bool {
	mode := os.Getenv("ADMIT_REVIEWED_FYI")
	require(mode == "true" || mode == "false", "commissioning must set ADMIT_REVIEWED_FYI to true or false")
	return mode == "true"
}

type conversation struct {
	fetch    func(context.Context, string) ([]byte, error)
	pages    map[string][]byte
	comments map[int64]bool
}

func (r *conversation) Get(ctx context.Context, path string, target any) error {
	isComments := strings.HasPrefix(path, fyiPath+"/comments?per_page=100")
	require(path == fyiPath || isComments, "unexpected conversation endpoint")
	raw, seen := r.pages[path]
	if !seen {
		var err error
		raw, err = r.fetch(ctx, path)
		if err != nil {
			return err
		}
		if isComments {
			var comments []struct {
				ID        int64
				User      struct{ Login string }
				CreatedAt time.Time `json:"created_at"`
			}
			if err := json.Unmarshal(raw, &comments); err != nil {
				return err
			}
			require(comments != nil && len(comments) <= 100, "malformed comment page")
			for _, comment := range comments {
				require(comment.ID > 0 && !r.comments[comment.ID] && comment.User.Login != "" && !comment.CreatedAt.IsZero(), "duplicate or incomplete comment while paging")
				r.comments[comment.ID] = true
			}
			r.pages[path] = raw
		}
	}
	return json.Unmarshal(raw, target)
}
func livePublic(ctx context.Context, path string) ([]byte, error) {
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("unexpected GitHub redirect") }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/"+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "snapforge-cutover-readonly")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s returned %s", path, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}
func checkConversation(get func(context.Context, string) ([]byte, error)) {
	ctx := context.Background()
	reader := conversation{fetch: get, pages: map[string][]byte{}, comments: map[int64]bool{}}
	type issue struct {
		ID       int64
		Number   int
		URL      string `json:"html_url"`
		State    string
		Comments int
		Updated  time.Time `json:"updated_at"`
		PR       *struct{} `json:"pull_request"`
	}
	var initial, final issue
	if err := reader.Get(ctx, fyiPath, &initial); err != nil {
		panic(err)
	}
	require(initial.ID == 6708213760 && initial.Number == 67 && initial.URL == "https://github.com/"+fyiRepo+"/issues/67" && initial.State == "open" && initial.PR == nil && !initial.Updated.IsZero(), "reviewed issue changed")
	c := notification.Candidate{Repository: fyiRepo, Number: 67, Kind: "issue", RequireOpen: true}
	prior := must(notification.ObservedFYI(ctx, &reader, c, time.Time{}))
	require(!prior, "reviewed issue already has the exact FYI from clwsgruk")
	require(must(notification.Eligible(ctx, &reader, c, notification.Login, time.Now().UTC())), "reviewed issue is no longer eligible for the FYI")
	if err := reader.Get(ctx, fyiPath, &final); err != nil {
		panic(err)
	}
	require(final == initial && len(reader.comments) == initial.Comments, "incomplete or changed conversation while paging")
}

func main() {
	fyi := fyiMode()
	if len(os.Args) > 1 {
		require(len(os.Args) == 2 && os.Args[1] == "--verify-fyi" && fyi, "unexpected verifier options")
		checkConversation(livePublic)
		return
	}
	expected := 9
	if fyi {
		expected = 10
	}
	head := os.Getenv("ADMISSION_HEAD")
	runID := must(strconv.ParseInt(os.Getenv("GITHUB_RUN_ID"), 10, 64))
	require(regexp.MustCompile("^[0-9a-f]{40}$").MatchString(head) && runID > priorRun && os.Getenv("GITHUB_RUN_ATTEMPT") == "1", "invalid admission coordinates")
	git("merge-base", "--is-ancestor", baseline, head)
	require(strings.TrimSpace(string(git("rev-parse", baseline+"^"))) == recovery && strings.TrimSpace(string(git("rev-parse", recovery+"^"))) == reservation, "unexpected immutable parent chain")
	run := operation.Run{Repository: repository, Workflow: operation.MonitorWorkflow, ID: runID, Attempt: 1}
	old := run
	old.ID = priorRun
	path := databranch.MonitorPlanPath(runID)
	require(len(git("ls-tree", head, "--", path)) == 0, "plan already exists")
	sourcePath := databranch.MonitorPlanPath(priorRun)
	require(object(head, sourcePath) == object(reservation, sourcePath), "original signed plan changed")
	original := must(databranch.DecodeMonitorPlan(file(head, sourcePath), old))
	receiptPath := databranch.RecoveryPath(47151704843, 1)
	require(object(head, receiptPath) == object(recovery, receiptPath), "recovery receipt changed")
	receipt := must(databranch.DecodeRecoveryReceipt(file(head, receiptPath), operation.Run{Repository: repository, Workflow: "maintenance.yml", ID: 47151704843, Attempt: 1}))
	require(receipt.InspectedHead == reservation && len(receipt.EventIDs) == 10 && len(original.Effects.Include) == 10 && len(original.Repairs.Include) == 0, "unexpected original batch")
	d := must(databranch.DecodeDashboard(file(head, databranch.DashboardPath)))
	require(d.LastScan != nil && d.LastScan.Run == run && d.LastScan.Status == databranch.ScanComplete && d.LastScan.OperationID == fmt.Sprintf("op-scan-%d", runID), "head does not contain this run's complete scan")
	scan := databranch.ResultHandoff{RunID: runID, RunAttempt: 1, OperationID: d.LastScan.OperationID, Phase: databranch.PhaseScan}
	scanReceipt := must(databranch.DecodeResultReceipt(file(head, scan.ReceiptPath()), scan))
	require(scanReceipt.Accepted && scanReceipt.Outcome == operation.OutcomeCompleted, "scan receipt did not authorize planning")
	require(original.DeferredRepair != nil && original.DeferredRepair.ObservedOpen("op-repair-auto-68506c2a8fd79466a4599eccc8728afe", "snapcrafters/webkitgtk-sdk", d.Observations.PullRequests), "expected WebKitGTK #63 no longer open in this scan")
	owner := operation.ClaimOwner{Run: run, Ref: "refs/heads/gha"}
	plan := databranch.MonitorPlan{SchemaVersion: databranch.RecordSchemaVersion, Owner: owner, Repairs: databranch.Matrix{Include: []databranch.WorkItem{}}, Effects: databranch.Matrix{Include: []databranch.WorkItem{}}, DeferredRepair: original.DeferredRepair, Deferred: 1}
	var changes []entry
	now := time.Now().UTC()
	for _, item := range original.Effects.Include {
		statePath := databranch.OperationPath(item.ID)
		require(object(head, statePath) == object(recovery, statePath), "operation changed after recovery: "+item.ID)
		record := must(databranch.DecodeOperationRecord(file(head, statePath)))
		op := &record.Operation
		require(op.Owner != nil && op.Owner.Run == old && op.Status == operation.StatusUnknown && op.Outcome == operation.OutcomeUnknown && len(op.Receipts) == 0 && len(record.Events) == 1 && record.TerminalRecovery != nil && op.Owner.Owns(*record.TerminalRecovery), "expected only the original unresolved recovery")
		require(op.ID == item.ID && op.Intent != nil && string(op.Intent.Action) == item.Route && op.Subject.Repository == item.Repository, "plan item disagrees with operation")
		evt := record.Events[0]
		require(record.TerminalEventID == evt.EventID && slices.Contains(receipt.EventIDs, evt.EventID), "unbound recovery reference")
		eventPath := databranch.EventPath(evt.EventID)
		require(object(head, eventPath) == object(recovery, eventPath), "immutable recovery event changed")
		audit := must(databranch.DecodeAuditRecord(file(head, eventPath)))
		require(audit.Accepted && audit.PayloadDigest == evt.PayloadDigest && audit.Entry.OperationID == op.ID && audit.Entry.Run != nil && *audit.Entry.Run == *record.TerminalRecovery, "recovered event differs from operation")
		if item.Route == string(operation.ActionNotify) {
			require(item.ID == fyiOperation && item.Repository == fyiRepo, "unexpected FYI operation")
			if !fyi {
				continue
			}
		} else {
			require(item.Route == string(operation.ActionEnable) || item.Route == string(operation.ActionRerun), "unexpected workflow control")
		}
		action, ok := databranch.AutomaticEffectFor(d, *op, false)
		require(ok && (action.ExpiresAt.IsZero() || now.Before(action.ExpiresAt)), "current scan no longer authorizes "+item.ID)
		if item.Route == string(operation.ActionNotify) {
			require(action.Effect != nil && action.Effect.IssueNumber == 67 && action.Effect.IssueKind == "issue", "the signed FYI no longer binds the reviewed issue")
		}
		index := slices.IndexFunc(d.Operations, func(candidate databranch.Operation) bool { return candidate.ID == item.ID })
		require(index >= 0 && reflect.DeepEqual(d.Operations[index], *op), "projection differs from the original recovery")
		// Historical event references and failed phases stay on this operation.
		// Only the superseded terminal marker and the current state are changed.
		record.TerminalEventID = ""
		record.TerminalRecovery = nil
		op.Owner = &owner
		op.Status = operation.StatusPending
		op.Outcome = ""
		op.Reason = ""
		op.CompletedAt = time.Time{}
		op.UpdatedAt = now
		d.Operations[index] = *op
		changes = append(changes, output(statePath, record))
		plan.Effects.Include = append(plan.Effects.Include, item)
	}
	require(len(changes) == expected, "unexpected number of reviewed effects")
	d.GeneratedAt = now
	dash := output(databranch.DashboardPath, d)
	must(databranch.DecodeDashboard([]byte(dash.Content)))
	p := output(path, plan)
	must(databranch.DecodeMonitorPlan([]byte(p.Content), run))
	changes = append(changes, dash, p)
	tree := strings.TrimSpace(string(git("rev-parse", head+"^{tree}")))
	payload := must(json.Marshal(struct {
		Base string  `json:"base_tree"`
		Tree []entry `json:"tree"`
	}{tree, changes}))
	_, err := os.Stdout.Write(append(bytes.Clone(payload), '\n'))
	if err != nil {
		panic(err)
	}
}
