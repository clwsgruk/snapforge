package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (s *Service) failedDetail(ctx context.Context, run map[string]any, options Options, now string, errorsFound *[]any) map[string]any {
	repo, _ := run["repo"].(string)
	runID, runOK := actionsID(run["id"])
	attempt, attemptOK := actionsID(run["run_attempt"])

	var (
		allJobs    []map[string]any
		complete   bool
		attemptURL string
	)

	if operation.ValidRepository(repo) && runOK && attemptOK {
		allJobs, complete = s.attemptJobs(ctx, repo, runID, attempt, now, errorsFound)
		attemptURL = fmt.Sprintf("https://github.com/%s/actions/runs/%s/attempts/%s", repo, runID, attempt)
	} else {
		*errorsFound = append(*errorsFound, collectorError(now, repo, "failed run has no exact workflow attempt", ""))
	}

	jobs, annotations, jobLogs := []map[string]any{}, []any{}, []any{}
	evidence := []databranch.JobEvidence{}
	logLines := []string{}
	invalidJobIDs := 0

	for _, job := range allJobs {
		conclusion := text(job["conclusion"])
		if conclusion != "failure" && conclusion != "timed_out" && conclusion != "startup_failure" && conclusion != "cancelled" {
			continue
		}

		jobID, valid := actionsID(job["id"])
		if !valid {
			complete = false
			invalidJobIDs++

			continue
		}

		items, annotationsOK := s.jobAnnotations(ctx, repo, job, options, now, errorsFound)
		// Ordinary cancelled siblings have no failure diagnostics. Platform
		// annotations, including on jobs with no log, must not be dropped.
		if conclusion == "cancelled" && annotationsOK && len(items) == 0 {
			continue
		}

		jobs = append(jobs, job)
		lines := []string{}
		excerpt := logExcerpt{}
		jobComplete := annotationsOK

		if conclusion != "cancelled" {
			log, err := s.github.JobLog(ctx, repo, jobID)
			if err != nil {
				jobComplete = false

				*errorsFound = append(*errorsFound, collectorError(now, repo+" job "+jobID, "failed to read job log for attempt "+attempt, err.Error()))
			} else {
				excerpt = extractFailureLog(log, options.FailedLogLines)
				lines = excerpt.Lines
				jobComplete = jobComplete && len(lines) > 0
				jobLogs = append(jobLogs, map[string]any{
					"job_id": jobID,
					"name":   job["name"],
					"url":    job["html_url"],
					"lines":  lines,
				})

				for _, line := range lines {
					logLines = append(logLines, fmt.Sprintf("[job %s: %s] %s", jobID, text(job["name"]), line))
				}
			}
		}

		messages := []string{}

		for _, item := range items {
			message := text(item["message"])
			if message == "" {
				message = text(item["title"])
			}

			if message != "" {
				messages = append(messages, message)
			}
		}

		annotations = append(annotations, mapsToAny(items)...)
		evidence = append(evidence, databranch.JobEvidence{
			ID:                 jobID,
			CompletedAt:        text(job["completed_at"]),
			Name:               text(job["name"]),
			URL:                text(job["html_url"]),
			Conclusion:         conclusion,
			Lines:              lines,
			Annotations:        messages,
			Complete:           jobComplete,
			EvidenceVersion:    1,
			LineSources:        excerpt.Sources,
			OmittedDiagnostics: excerpt.OmittedDiagnostics,
		})
	}

	if invalidJobIDs != 0 {
		message := fmt.Sprintf("omitted %d jobs with invalid numeric identities for attempt %s", invalidJobIDs, attempt)
		*errorsFound = append(*errorsFound, collectorError(now, repo+" run "+runID, message, ""))
	}

	return map[string]any{
		"collected_at":           now,
		"repo":                   repo,
		"run_id":                 run["id"],
		"run_url":                run["html_url"],
		"attempt":                attempt,
		"attempt_url":            attemptURL,
		"failed_jobs":            jobs,
		"annotations":            annotations,
		"failed_job_logs":        jobLogs,
		"failed_log_excerpt":     logLines,
		"log_excerpt_line_limit": len(logLines),
		"job_evidence":           evidence,
		"evidence_complete":      complete,
	}
}

// actionsID accepts an exact positive GitHub coordinate. The REST client uses
// json.Number for dynamic values, and typed callers may provide integers.
func actionsID(value any) (string, bool) {
	var id int64

	switch number := value.(type) {
	case json.Number:
		parsed, err := number.Int64()
		if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != number.String() {
			return "", false
		}

		return number.String(), true
	case int:
		id = int64(number)
	case int64:
		id = number
	default:
		return "", false
	}

	if id <= 0 {
		return "", false
	}

	return strconv.FormatInt(id, 10), true
}

func (s *Service) attemptJobs(ctx context.Context, repo, runID, attempt, now string, errorsFound *[]any) ([]map[string]any, bool) {
	jobs := []map[string]any{}
	path := fmt.Sprintf("repos/%s/actions/runs/%s/attempts/%s/jobs?per_page=100", repo, runID, attempt)

	for page := 1; page <= 100; page++ {
		request := path
		if page > 1 {
			request += fmt.Sprintf("&page=%d", page)
		}

		response := struct {
			Jobs []map[string]any `json:"jobs"`
		}{}
		if !s.get(ctx, request, &response, repo+" run "+runID, now, errorsFound) {
			return jobs, false
		}

		jobs = append(jobs, response.Jobs...)
		if len(response.Jobs) < 100 {
			return jobs, true
		}
	}

	*errorsFound = append(*errorsFound, collectorError(now, repo+" run "+runID, "attempt job enumeration exceeded safety limit", ""))

	return jobs, false
}

func (s *Service) jobAnnotations(ctx context.Context, repo string, job map[string]any, options Options, now string, errorsFound *[]any) ([]map[string]any, bool) {
	parts := strings.Split(text(job["check_run_url"]), "/check-runs/")
	if len(parts) != 2 || parts[1] == "" {
		return nil, false
	}

	limit := options.FailedAnnotationLimit
	if limit <= 0 {
		limit = 20
	}

	items := []map[string]any{}

	path := fmt.Sprintf("repos/%s/check-runs/%s/annotations?per_page=%d", repo, parts[1], min(limit, 100))
	if !s.get(ctx, path, &items, repo+" job "+text(job["id"]), now, errorsFound) {
		return nil, false
	}

	// A full page may hide further diagnostics. Fail closed instead of treating
	// an incomplete annotation sample as consensus across the complete job.
	return items, len(items) < min(limit, 100)
}
