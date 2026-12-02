package action

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/github"
)

var errRemoteUnavailable = errors.New("remote unavailable")

var errUnexpectedStagerCommand = errors.New("stager issued a command beyond the scripted responses")

type publicationResponse struct {
	output string
	err    error
}

type publicationCall struct {
	arguments []string
}

type publicationSpy struct {
	responses []publicationResponse
	calls     []publicationCall
}

func (p *publicationSpy) run(_ context.Context, arguments ...string) (string, error) {
	p.calls = append(p.calls, publicationCall{arguments: slices.Clone(arguments)})

	index := len(p.calls) - 1
	if index >= len(p.responses) {
		return "", errUnexpectedStagerCommand
	}

	response := p.responses[index]

	return response.output, response.err
}

func TestSubmitCommandsBindApprovedIdentities(t *testing.T) {
	const (
		created  = `{"html_url":"https://github.com/upstream/project/pull/1","head":{"ref":"repair/finding","sha":"staging-sha","repo":{"full_name":"operator/project"}},"base":{"ref":"main","sha":"base-sha","repo":{"full_name":"upstream/project"}}}`
		existing = "[[" + created + "]]"
	)

	fresh := []publicationResponse{{output: "main"}, {output: "base-sha"}, {output: "staging-sha"}, {output: "[[]]"}}
	recheck := []publicationResponse{{output: "main"}, {output: "base-sha"}, {output: "staging-sha"}}

	tests := []struct {
		name       string
		responses  []publicationResponse
		wantURL    string
		wantError  error
		wantCreate bool
	}{
		{
			name:       "create approved pull request",
			responses:  slices.Concat(fresh, recheck, []publicationResponse{{output: created}}),
			wantURL:    "https://github.com/upstream/project/pull/1",
			wantCreate: true,
		},
		{
			name:       "reject a returned head different from the authenticated approval",
			responses:  slices.Concat(fresh, recheck, []publicationResponse{{output: strings.Replace(created, "staging-sha", "other-sha", 1)}}),
			wantError:  errUnverifiedPullRequest,
			wantCreate: true,
		},
		{
			name:       "reject a returned base different from the authenticated approval",
			responses:  slices.Concat(fresh, recheck, []publicationResponse{{output: strings.Replace(created, "base-sha", "other-sha", 1)}}),
			wantError:  errUnverifiedPullRequest,
			wantCreate: true,
		},
		{
			name:      "fork moved while refreshing the approval",
			responses: slices.Concat(fresh, []publicationResponse{{output: "main"}, {output: "base-sha"}, {output: "changed-head"}}),
			wantError: errChangedStagingBranch,
		},
		{
			name: "reuse existing pull request without mutation",
			responses: []publicationResponse{
				{output: "main"},
				{output: "base-sha"},
				{output: "staging-sha"},
				{output: existing},
			},
			wantURL: "https://github.com/upstream/project/pull/1",
		},
		{
			name:      "changed target prevents staging lookup and mutation",
			responses: []publicationResponse{{output: "main"}, {output: "changed-base"}},
			wantError: errChangedTargetBranch,
		},
		{
			name:      "changed staging commit prevents pull request lookup and mutation",
			responses: []publicationResponse{{output: "main"}, {output: "base-sha"}, {output: "changed-staging"}},
			wantError: errChangedStagingBranch,
		},
		{
			name:      "branch read failure stops publication",
			responses: []publicationResponse{{err: errRemoteUnavailable}},
			wantError: errRemoteUnavailable,
		},
		{
			name:      "target commit read failure stops publication",
			responses: []publicationResponse{{output: "main"}, {err: errRemoteUnavailable}},
			wantError: errRemoteUnavailable,
		},
		{
			name:      "staging commit read failure stops publication",
			responses: []publicationResponse{{output: "main"}, {output: "base-sha"}, {err: errRemoteUnavailable}},
			wantError: errRemoteUnavailable,
		},
		{
			name: "pull request read failure never creates",
			responses: []publicationResponse{
				{output: "main"},
				{output: "base-sha"},
				{output: "staging-sha"},
				{err: errRemoteUnavailable},
			},
			wantError: errRemoteUnavailable,
		},
		{
			name:       "creation failure is preserved",
			responses:  slices.Concat(fresh, recheck, []publicationResponse{{err: errRemoteUnavailable}, {output: "[[]]"}}),
			wantError:  errRemoteUnavailable,
			wantCreate: true,
		},
		{
			name:       "lost creation response reconciles the exact remote commit",
			responses:  slices.Concat(fresh, recheck, []publicationResponse{{err: errRemoteUnavailable}, {output: existing}}),
			wantURL:    "https://github.com/upstream/project/pull/1",
			wantCreate: true,
		},
		{
			name: "lost response with a different base remains unresolved",
			responses: slices.Concat(fresh, recheck, []publicationResponse{
				{err: errRemoteUnavailable},
				{output: strings.Replace(existing, "base-sha", "other-base", 1)},
			}),
			wantError:  errRemoteUnavailable,
			wantCreate: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spy := &publicationSpy{responses: tc.responses}

			url, err := (GitHubPullRequests{cli: github.RepositoryCLI{Run: spy.run}}).Submit(t.Context(), SubmitInput{
				Repository: "upstream/project", StagingRepository: "operator/project", Branch: "repair/finding",
				StagingCommitSHA: "staging-sha", BaseSHA: "base-sha", Title: "fix: repair", Body: "Approved description.",
			})
			if !errors.Is(err, tc.wantError) {
				t.Errorf("Submit() error = %v, want %v", err, tc.wantError)
			}

			if url != tc.wantURL {
				t.Errorf("URL = %q, want %q", url, tc.wantURL)
			}

			lookup := []string{
				"api", "repos/upstream/project/pulls", "--method", "GET", "--paginate", "--slurp",
				"-f", "state=all", "-f", "head=operator:repair/finding", "-f", "base=main",
			}
			commands := [][]string{
				{"repo", "view", "upstream/project", "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name"},
				{"api", "repos/upstream/project/git/ref/heads/main", "--jq", ".object.sha"},
				{"api", "repos/operator/project/git/ref/heads/repair/finding", "--jq", ".object.sha"},
				lookup,
				{"repo", "view", "upstream/project", "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name"},
				{"api", "repos/upstream/project/git/ref/heads/main", "--jq", ".object.sha"},
				{"api", "repos/operator/project/git/ref/heads/repair/finding", "--jq", ".object.sha"},
				{"api", "repos/upstream/project/pulls", "--method", "POST", "-f", "base=main", "-f", "head=operator:repair/finding", "-f", "title=fix: repair", "-f", "body=Approved description."},
				lookup,
			}

			if len(spy.calls) != len(tc.responses) {
				t.Fatalf("command count = %d, want %d", len(spy.calls), len(tc.responses))
			}

			creates := 0

			for i, call := range spy.calls {
				if !slices.Equal(call.arguments, commands[i]) {
					t.Errorf("command[%d] arguments = %q, want %q", i, call.arguments, commands[i])
				}

				if slices.Contains(call.arguments, "POST") {
					creates++
				}
			}

			if (creates == 1) != tc.wantCreate || creates > 1 {
				t.Errorf("pull request creations = %d, wantCreate = %v", creates, tc.wantCreate)
			}
		})
	}
}
