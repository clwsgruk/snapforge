package triage

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/clwsgruk/snapforge/internal/observation"
)

func TestAuditedDeterministicFailuresBypassAgent(t *testing.T) {
	for _, test := range []struct {
		name           string
		path           string
		job            string
		diagnostic     string
		annotation     string
		classifier     string
		recovery       RecoveryPolicy
		disposition    observation.Disposition
		wantValidation []string
		alsoMatched    []string
	}{
		{
			name:        "git500",
			diagnostic:  "fatal: unable to access 'https://git.videolan.org/git/ffmpeg/nv-codec-headers.git/': The requested URL returned error: 500",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "curl504",
			diagnostic:  "##[group]Run update\ncurl -fsSL https://api.github.com/repos/helm/helm/releases\n##[endgroup]\ncurl: (22) The requested URL returned error: 504",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:       "nano-version-sync",
			diagnostic: "2026-12-05T18:34:27.6841986Z curl: (28) Failed to connect to ftp.gnu.org port 443 after 136384 ms: Could not connect to server",
			classifier: "external-transport", disposition: observation.Transient,
		},
		{
			name: "webkitgtk-sdk-arm64",
			diagnostic: archiveRequestLog("http://ftpmaster.internal/ubuntu/pool/universe/d/dav1d/libdav1d7_1.4.1-1build1_arm64.deb", 200) + "\n" +
				archiveRequestLog("http://ftpmaster.internal/ubuntu/pool/universe/libg/libgav1/libgav1-1_0.18.0-1build3_arm64.deb", 407) + "\n" +
				"Failed to fetch package from http://ftpmaster.internal/ubuntu/pool/universe/libg/libgav1/libgav1-1_0.18.0-1build3_arm64.deb.",
			classifier: "launchpad-archive-unavailable", disposition: observation.Transient,
		},
		{
			name:        "launchpad504",
			diagnostic:  "fatal: unable to access 'https://git.launchpad.net/example/': The requested URL returned error: 504",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "launchpad-archive-timeout",
			diagnostic:  "E: Failed to fetch http://ftpmaster.internal/ubuntu/pool/main/g/glibc/libc6-dev_armhf.deb  Could not connect to ftpmaster.internal:80 (10.0.0.1), connection timed out",
			classifier:  "launchpad-archive-unavailable",
			disposition: observation.Transient,
		},
		{
			name:        "git-tls-termination",
			diagnostic:  "fatal: unable to access 'https://git.launchpad.net/~snapcrafters-bot/example/': GnuTLS recv error (-110): The TLS connection was non-properly terminated.\nCould not find snap artefact 'terragrunt_1.1.5_arm64.snap'",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "proxy",
			diagnostic:  "fatal: unable to access 'https://git.launchpad.net/example/': Proxy CONNECT aborted",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "snap-eof",
			diagnostic:  "Download snap \"snapd\" (unexpected EOF)",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "proxy-html",
			diagnostic:  "<title>502 Proxy Error</title>\n<body>\nThe proxy server could not handle the request: Error reading from remote server",
			classifier:  "external-transport",
			disposition: observation.Transient,
		},
		{
			name:        "runner-allocation",
			annotation:  "The job was not acquired by Runner of type hosted even after multiple attempts",
			classifier:  "github-platform",
			disposition: observation.Transient,
		},
		{
			name:        "actions-internal",
			annotation:  "GitHub Actions has encountered an internal error when running your job.",
			classifier:  "github-platform",
			disposition: observation.Transient,
		},
		{
			name:        "job-timeout",
			annotation:  "The job has exceeded the maximum execution time of 6h0m0s",
			classifier:  "github-job-timeout",
			recovery:    RecoveryGitHubTimeout,
			disposition: observation.Transient,
		},
		{
			name:        "lxd-permissions",
			diagnostic:  "LXD requires additional permissions",
			classifier:  "runner-lxd-access",
			disposition: observation.Blocked,
		},
		{
			name:        "lxd-socket",
			diagnostic:  "LXD unix socket /var/snap/lxd/common/lxd/unix.socket not accessible: permission denied",
			classifier:  "runner-lxd-access",
			disposition: observation.Blocked,
		},
		{
			name:        "copilot-model",
			job:         "copilot-pull-request-reviewer",
			diagnostic:  "CAPIError: 400 The requested model is not supported.",
			classifier:  "copilot-model-configuration",
			disposition: observation.Blocked,
		},
		{
			name:           "deprecated-action",
			wantValidation: []string{"github-workflow"},
			diagnostic:     "This request has been automatically failed because it uses a deprecated version of `actions/upload-artifact: v3`.",
			classifier:     "retired-upload-artifact",
			disposition:    observation.NonTransient,
		},
		{
			name:           "architecture",
			wantValidation: []string{"snapcraft-architecture"},
			diagnostic:     "Cannot use --build-on, architecture list is already set in snapcraft.yaml.",
			classifier:     "snapcraft-architecture-conflict",
			disposition:    observation.NonTransient,
		},
		{
			name:           "desktop",
			wantValidation: []string{"desktop-entry"},
			diagnostic:     "While reading discord.desktop: option 'MimeType' in section 'Desktop Entry' already exists",
			classifier:     "desktop-duplicate-mimetype",
			disposition:    observation.NonTransient,
		},
		{
			name:        "pages-outage",
			path:        "dynamic/pages/pages-build-deployment",
			diagnostic:  "No server is currently available to service your request",
			classifier:  "github-pages-unavailable",
			disposition: observation.Transient,
		},
		{
			name:        "pages-retry",
			path:        "dynamic/pages/pages-build-deployment",
			diagnostic:  "Deployment failed, try again later.",
			classifier:  "github-pages-state",
			recovery:    "pages-state",
			disposition: observation.Transient,
		},
		{
			name:        "pages-conflict",
			path:        "dynamic/pages/pages-build-deployment",
			diagnostic:  "Deployment request failed due to in progress deployment. Please cancel abc first or wait for it to complete.",
			classifier:  "github-pages-state",
			recovery:    "pages-state",
			disposition: observation.Transient,
		},
		{
			name:        "remote-build-request",
			diagnostic:  "snapcraft remote-build\nBuild request failed",
			classifier:  "remote-build-request",
			disposition: observation.Transient,
		},
		{
			name:        "remote-source-upload",
			diagnostic:  "Could not find repository at path ~snapcrafters-bot/snapcrafters-bot-craft-remote-build/+git/snapcraft-terraform-ee4c2fcabb3ea945b93173a962b70673\nCould not find build log\nCould not find snap artefact 'terraform_1.16.3_arm64.snap'",
			classifier:  "remote-build-request",
			disposition: observation.Transient,
		},
		{
			name: "codeload-download", diagnostic: "Failed to download archive https://codeload.github.com/example",
			classifier: "codeload-download", disposition: observation.Transient,
		},
		{
			name: "launchpad-git", diagnostic: "fatal: unable to access 'https://git.launchpad.net/example': The requested URL returned error: 503",
			classifier: "launchpad-git-unavailable", disposition: observation.Transient, alsoMatched: []string{"external-transport"},
		},
		{
			name: "pages-deploy-operation", diagnostic: "##[group]Run actions/deploy-pages@v4\nDeployment failed, try again later.",
			classifier: "github-pages-state", disposition: observation.Transient, recovery: RecoveryPagesState,
		},
		{
			name: "validator-union", diagnostic: "uses a deprecated version of actions/upload-artifact: v3\noption 'MimeType' already exists",
			classifier: "retired-upload-artifact", disposition: observation.NonTransient,
			alsoMatched: []string{"desktop-duplicate-mimetype"}, wantValidation: []string{"desktop-entry", "github-workflow"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Fatal("deterministic failure invoked classification agent")

				return Signal{}, nil
			})
			input := Input{
				Finding:      observation.Finding{Repository: "snapcrafters/example"},
				WorkflowPath: test.path,
			}
			job := JobEvidence{
				ID:         "123",
				Name:       test.job,
				Conclusion: "failure",
				Complete:   true,
				Lines:      strings.Split(test.diagnostic, "\n"),
			}

			if test.annotation != "" {
				job.Annotations = []string{test.annotation}
				job.Conclusion = "cancelled"
			}

			result, jobs, err := New(Registry(), agent).ClassifyJobs(t.Context(), input, capturedJobs([]JobEvidence{job}), true)
			if err != nil {
				t.Fatalf("classify deterministic failure: %v", err)
			}

			wantMatches := append([]string{test.classifier}, test.alsoMatched...)
			slices.Sort(wantMatches)

			if len(jobs) != 1 || jobs[0].ExcludedReason != "" || !slices.Equal(matchIDs(jobs[0].Matches), wantMatches) {
				t.Errorf("job matches = %+v, want %v", jobs, wantMatches)
			}

			if !slices.Equal(result.Constraints, []RecoveryPolicy{test.recovery}) {
				t.Errorf("recovery constraints = %v, want [%q]", result.Constraints, test.recovery)
			}

			if !result.Authoritative {
				t.Errorf("deterministic failure must be authoritative: %+v", result)
			}

			if result.ClassifierID != test.classifier {
				t.Errorf("classifier = %q, want %q", result.ClassifierID, test.classifier)
			}

			if result.Disposition != test.disposition {
				t.Errorf("disposition = %q, want %q", result.Disposition, test.disposition)
			}

			if result.Recovery != test.recovery {
				t.Errorf("recovery = %q, want %q", result.Recovery, test.recovery)
			}

			if !slices.Equal(result.Validation, test.wantValidation) {
				t.Errorf("validators = %v, want %v", result.Validation, test.wantValidation)
			}
		})
	}
}

func matchIDs(matches []Match) []string {
	ids := make([]string, 0, len(matches))
	for _, match := range matches {
		ids = append(ids, match.ClassifierID)
	}

	slices.Sort(ids)

	return ids
}

func TestSingleUnclassifiedJobUsesSingularReviewMessage(t *testing.T) {
	job := JobEvidence{
		ID:          "123",
		Name:        "release",
		Conclusion:  "cancelled",
		Complete:    true,
		Annotations: []string{"The operation was canceled."},
	}
	input := Input{Finding: observation.Finding{Repository: "snapcrafters/example"}}

	result, _, err := New(Registry(), nil).ClassifyJobs(t.Context(), input, capturedJobs([]JobEvidence{job}), true)
	if err != nil {
		t.Fatalf("classify unclassified job: %v", err)
	}

	if result.ClassifierID != "unclassified-job" {
		t.Errorf("classifier = %q, want unclassified-job", result.ClassifierID)
	}

	wantSummary := "The failed job does not have an authoritative recovery or repair decision; review this job."
	if result.Summary != wantSummary {
		t.Errorf("summary = %q, want %q", result.Summary, wantSummary)
	}
}

func TestDependentMatrixCancellationsDoNotBlockFailedJobDecision(t *testing.T) {
	jobs := []JobEvidence{
		{
			ID:         "1",
			Name:       "release.armhf",
			Conclusion: "failure",
			Complete:   true,
			Lines:      []string{"E: Failed to fetch http://ftpmaster.internal/ubuntu/pool/main/g/glibc/libc6-dev_armhf.deb  Unable to connect to ftpmaster.internal:80:"},
		},
		{
			ID:          "2",
			Name:        "release.amd64",
			Conclusion:  "cancelled",
			Complete:    true,
			Annotations: []string{`The strategy configuration was canceled because "release.armhf" failed`, "The operation was canceled."},
		},
	}
	agent := classifierFunc(func(context.Context, Input) (Signal, error) {
		t.Fatal("deterministic failure invoked classification agent")

		return Signal{}, nil
	})

	result, results, err := New(Registry(), agent).ClassifyJobs(t.Context(), Input{Finding: observation.Finding{Repository: "snapcrafters/example"}}, capturedJobs(jobs), true)
	if err != nil || !result.Authoritative || result.ClassifierID != "launchpad-archive-unavailable" || result.Disposition != observation.Transient {
		t.Fatalf("result=%+v jobs=%+v err=%v", result, results, err)
	}

	if len(results) != 2 || results[0].Job.ID != "1" || results[1].ExcludedReason != "dependent-matrix-cancellation" {
		t.Fatalf("results=%+v, want only causal failed job", results)
	}
}

func TestInconclusiveJobPreservesSymptomsAndRequestsDiagnosis(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic, weakRule string
	}{
		{name: "authentication", diagnostic: "Requires authentication"},
		{name: "generic exit", diagnostic: "Process completed with exit code 1."},
		{name: "store policy", diagnostic: "human review required due to classic confinement declaration\nreview-tools.snap-review failed"},
		{name: "quoted request", diagnostic: "snapcraft remote-build\nunit test failed: expected message Build request failed"},
		{name: "compiler diagnostic", diagnostic: "main.cpp:12:3: error: unknown type", weakRule: "build-diagnostic"},
		{name: "missing artifact", diagnostic: "foo.snap does not exist", weakRule: "remote-build-artifact"},
		{name: "remote wait", diagnostic: "timed out waiting for build", weakRule: "remote-build-artifact"},
		{name: "Snapcraft unknown", diagnostic: "snapcraft internal error: NotFound()", weakRule: "snapcraft-internal-unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				calls++

				return Signal{}, nil
			})
			jobs := capturedJobs([]JobEvidence{{ID: "1", Conclusion: "failure", Complete: true, Lines: strings.Split(tc.diagnostic, "\n")}})

			result, audit, err := New(Registry(), agent).ClassifyJobs(t.Context(), Input{Finding: observation.Finding{Repository: "example/repo"}}, jobs, true)
			if err != nil || calls != 1 || result.ClassifierID != "unclassified-job" || result.Disposition != observation.Unknown ||
				result.Authoritative || !result.ReviewRequired || result.Recovery != RecoveryOrdinary || len(result.Validation) != 0 ||
				!slices.Equal(result.Constraints, []RecoveryPolicy{RecoveryOrdinary}) {
				t.Fatalf("assessment=%+v calls=%d err=%v", result, calls, err)
			}

			var want []string
			if tc.weakRule != "" {
				want = []string{tc.weakRule}
			}

			if len(audit) != 1 || audit[0].ExcludedReason != "" || !slices.Equal(matchIDs(audit[0].Matches), want) {
				t.Errorf("job diagnoses = %+v, want %v", audit, want)
			}
		})
	}
}

func TestAmbiguousDiagnosticsDoNotAuthorizeReruns(t *testing.T) {
	for _, lines := range [][]string{
		{"Could not find repository at path ~example/project/+git/source"},
		{"Could not find repository at path /tmp/snapcraft-project"},
		{"main.cpp:12:3: error: unknown type", "foo.snap does not exist"},
		{"rustup could not choose a version of rustc", "foo.snap does not exist"},
		{"Instance is not running"},
		{"HTTP 503 is expected by this unit test"},
		{"GnuTLS recv error (-110): The TLS connection was non-properly terminated."},
		{"fatal: unable to access 'https://example.org/': server certificate verification failed."},
		{"fatal: unable to access 'https://example.org/': GnuTLS recv error (-54): Error in the pull function."},
		{"fatal: unable to access 'https://example.org/'", "GnuTLS recv error (-110): The TLS connection was non-properly terminated."},
		{"curl -f https://example.org", "curl: (22) The requested URL returned error: 403"},
		{"curl -f https://example.org", "##[end-action outcome=success;conclusion=success]", "curl: (22) The requested URL returned error: 504"},
		{"GitHub Actions has encountered an internal error when running your job."},
		{"Deployment failed, try again later."},
		{"downloaded from git.launchpad.net", "test: requested URL returned error: 503"},
		{"codeload.github.com", "failed to download archive from an unrelated host"},
		{"snapcraft internal error: ValueError()", "expected exception in application test: SSLEOFError"},
		{"The job has exceeded the maximum execution time of 6h0m0s"},
	} {
		result, _, err := New(Registry(), nil).classifyRules(t.Context(), Input{
			Finding: observation.Finding{Repository: "snapcrafters/example"},
			Lines:   lines,
		})
		if err != nil || result.Authoritative {
			t.Fatalf("lines=%v result=%+v err=%v", lines, result, err)
		}
	}
}

func TestJobConsensusRejectsMixedIncompleteAndSuccessfulNoise(t *testing.T) {
	service := JobEvidence{
		ID:         "1",
		Conclusion: "failure",
		Complete:   true,
		Lines:      []string{"snapcraft internal error: ServerError()"},
	}
	source := JobEvidence{
		ID:         "2",
		Conclusion: "failure",
		Complete:   true,
		Lines:      []string{"main.cpp:12:3: error: unknown type", "foo.snap does not exist"},
	}
	blocked := JobEvidence{
		ID:         "3",
		Conclusion: "failure",
		Complete:   true,
		Lines:      []string{"LXD requires additional permissions"},
	}

	for _, test := range []struct {
		name                    string
		jobs                    []JobEvidence
		complete, authoritative bool
	}{
		{"mixed-source", []JobEvidence{service, source}, true, false},
		{"mixed-blocked", []JobEvidence{service, blocked}, true, false},
		{"missing-job-page", []JobEvidence{service}, false, false},
		{"missing-log", []JobEvidence{service, {
			ID:         "4",
			Conclusion: "failure",
		}}, true, false},
		{"success-noise", []JobEvidence{service, {
			ID:         "2",
			Conclusion: "success",
			Lines:      source.Lines,
		}}, true, true},
		{"same-job-conflict", []JobEvidence{{
			ID:         "1",
			Complete:   true,
			Conclusion: "failure",
			Lines:      append(append([]string(nil), service.Lines...), source.Lines...),
		}}, true, false},
		{"all-transient", []JobEvidence{service, {
			ID:         "5",
			Complete:   true,
			Conclusion: "failure",
			Lines:      []string{"Download snap \"go\" (unexpected EOF)"},
		}}, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			agent := classifierFunc(func(context.Context, Input) (Signal, error) {
				t.Fatal("unsafe or conclusive evidence reached agent")

				return Signal{}, nil
			})
			input := Input{Finding: observation.Finding{Repository: "snapcrafters/example"}}

			result, _, err := New(Registry(), agent).ClassifyJobs(t.Context(), input, capturedJobs(test.jobs), test.complete)
			if err != nil || result.Authoritative != test.authoritative {
				t.Fatalf("result=%+v err=%v", result, err)
			}
		})
	}
}
