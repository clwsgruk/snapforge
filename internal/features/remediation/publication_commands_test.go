package remediation

import (
	"context"
	"errors"
	"slices"
	"testing"
)

var errUnexpectedStagerCommand = errors.New("stager issued a command beyond the scripted responses")

type publicationResponse struct {
	output string
	err    error
}

type publicationCall struct {
	directory string
	name      string
	arguments []string
}

type publicationSpy struct {
	responses []publicationResponse
	calls     []publicationCall
}

func (p *publicationSpy) run(_ context.Context, directory, name string, arguments ...string) (string, error) {
	p.calls = append(p.calls, publicationCall{directory: directory, name: name, arguments: slices.Clone(arguments)})

	index := len(p.calls) - 1
	if index >= len(p.responses) {
		return "", errUnexpectedStagerCommand
	}

	response := p.responses[index]

	return response.output, response.err
}

func TestCurrentBaseCommands(t *testing.T) {
	tests := []struct {
		name       string
		responses  []publicationResponse
		wantBranch string
		wantSHA    string
		wantError  error
	}{
		{
			name:       "default branch and commit are trimmed",
			responses:  []publicationResponse{{output: " main \n"}, {output: " base-sha \n"}},
			wantBranch: "main",
			wantSHA:    "base-sha",
		},
		{
			name:      "branch read failure stops before commit lookup",
			responses: []publicationResponse{{err: errRemoteUnavailable}},
			wantError: errRemoteUnavailable,
		},
		{
			name:       "commit lookup failure preserves branch",
			responses:  []publicationResponse{{output: "main\n"}, {err: errRemoteUnavailable}},
			wantBranch: "main",
			wantError:  errRemoteUnavailable,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spy := &publicationSpy{responses: tc.responses}

			branch, sha, err := (GitHubStager{command: spy.run}).CurrentBase(t.Context(), "upstream/project")
			if !errors.Is(err, tc.wantError) {
				t.Errorf("CurrentBase() error = %v, want %v", err, tc.wantError)
			}

			if branch != tc.wantBranch {
				t.Errorf("branch = %q, want %q", branch, tc.wantBranch)
			}

			if sha != tc.wantSHA {
				t.Errorf("SHA = %q, want %q", sha, tc.wantSHA)
			}

			commands := [][]string{
				{"repo", "view", "upstream/project", "--json", "defaultBranchRef", "--jq", ".defaultBranchRef.name"},
				{"api", "repos/upstream/project/git/ref/heads/main", "--jq", ".object.sha"},
			}

			if len(spy.calls) != len(tc.responses) {
				t.Fatalf("command count = %d, want %d", len(spy.calls), len(tc.responses))
			}

			for i, call := range spy.calls {
				if call.directory != "" {
					t.Errorf("command[%d] directory = %q, want empty", i, call.directory)
				}

				if call.name != "gh" {
					t.Errorf("command[%d] executable = %q, want gh", i, call.name)
				}

				if !slices.Equal(call.arguments, commands[i]) {
					t.Errorf("command[%d] arguments = %q, want %q", i, call.arguments, commands[i])
				}
			}
		})
	}
}

func TestSubmitCommandsBindApprovedIdentities(t *testing.T) {
	const existing = `[[{"html_url":"https://github.com/upstream/project/pull/1","head":{"ref":"repair/finding","sha":"staging-sha","repo":{"full_name":"operator/project"}},"base":{"ref":"main","repo":{"full_name":"upstream/project"}}}]]`

	tests := []struct {
		name       string
		responses  []publicationResponse
		wantURL    string
		wantError  error
		wantCreate bool
	}{
		{
			name: "create approved pull request",
			responses: []publicationResponse{
				{output: " main \n"},
				{output: " base-sha \n"},
				{output: " staging-sha \n"},
				{output: "[[]]"},
				{output: " https://github.com/upstream/project/pull/1 \n"},
			},
			wantURL:    "https://github.com/upstream/project/pull/1",
			wantCreate: true,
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
			name: "creation failure is preserved",
			responses: []publicationResponse{
				{output: "main"},
				{output: "base-sha"},
				{output: "staging-sha"},
				{output: "[[]]"},
				{err: errRemoteUnavailable},
				{output: "[[]]"},
			},
			wantError:  errRemoteUnavailable,
			wantCreate: true,
		},
		{
			name: "lost creation response reconciles the exact remote commit",
			responses: []publicationResponse{
				{output: "main"},
				{output: "base-sha"},
				{output: "staging-sha"},
				{output: "[[]]"},
				{err: errRemoteUnavailable},
				{output: existing},
			},
			wantURL:    "https://github.com/upstream/project/pull/1",
			wantCreate: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spy := &publicationSpy{responses: tc.responses}

			url, err := (GitHubStager{command: spy.run}).Submit(t.Context(), SubmitInput{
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
				{"pr", "create", "--repo", "upstream/project", "--base", "main", "--head", "operator:repair/finding", "--title", "fix: repair", "--body", "Approved description."},
				lookup,
			}

			if len(spy.calls) != len(tc.responses) {
				t.Fatalf("command count = %d, want %d", len(spy.calls), len(tc.responses))
			}

			creates := 0

			for i, call := range spy.calls {
				if call.directory != "" {
					t.Errorf("command[%d] directory = %q, want empty", i, call.directory)
				}

				if call.name != "gh" {
					t.Errorf("command[%d] executable = %q, want gh", i, call.name)
				}

				if !slices.Equal(call.arguments, commands[i]) {
					t.Errorf("command[%d] arguments = %q, want %q", i, call.arguments, commands[i])
				}

				if len(call.arguments) >= 2 && call.arguments[0] == "pr" && call.arguments[1] == "create" {
					creates++
				}
			}

			if (creates == 1) != tc.wantCreate || creates > 1 {
				t.Errorf("pull request creations = %d, wantCreate = %v", creates, tc.wantCreate)
			}
		})
	}
}
