package collection

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func (s *Service) failedDetail(ctx context.Context, run map[string]any, options Options, now string, errorsFound *[]any) map[string]any {
	repo, runID, attempt := text(run["repo"]), text(run["id"]), text(run["run_attempt"])
	if attempt == "" {
		attempt = "1"
	}

	allJobs, complete := s.attemptJobs(ctx, repo, runID, attempt, now, errorsFound)
	jobs, annotations, jobLogs := []map[string]any{}, []any{}, []any{}
	evidence := []snapshot.JobEvidence{}
	logLines := []string{}
	invalidJobIDs := 0

	for _, job := range allJobs {
		conclusion := text(job["conclusion"])
		if conclusion != "failure" && conclusion != "timed_out" && conclusion != "startup_failure" && conclusion != "cancelled" {
			continue
		}

		jobID, valid := jobEvidenceID(job["id"])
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
		evidence = append(evidence, snapshot.JobEvidence{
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
		"attempt_url":            fmt.Sprintf("https://github.com/%s/actions/runs/%s/attempts/%s", repo, runID, attempt),
		"failed_jobs":            jobs,
		"annotations":            annotations,
		"failed_job_logs":        jobLogs,
		"failed_log_excerpt":     logLines,
		"log_excerpt_line_limit": len(logLines),
		"job_evidence":           evidence,
		"evidence_complete":      complete,
	}
}

// jobEvidenceID validates numeric metadata before forming diagnostic endpoints.
// Nonnumeric values retain the historical opaque identity formatting.
func jobEvidenceID(value any) (string, bool) {
	var coordinate int64

	switch number := value.(type) {
	case json.Number:
		result, err := number.Int64()
		if err != nil || result <= 0 {
			return "", false
		}

		coordinate = result
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		result, err := strconv.ParseInt(fmt.Sprint(number), 10, 64)
		if err != nil || result <= 0 {
			return "", false
		}

		coordinate = result
	case float64:
		if !(number > 0 && number <= 1<<53-1 && math.Trunc(number) == number) {
			return "", false
		}

		coordinate = int64(number)
	case float32:
		// Go float32 inputs can already be rounded beyond their own safe range.
		// JSON intake produces Number, so this guards historical typed inputs.
		result := float64(number)
		if !(result > 0 && result <= 1<<24-1 && math.Trunc(result) == result) {
			return "", false
		}

		coordinate = int64(result)
	default:
		return text(value), true
	}

	return strconv.FormatInt(coordinate, 10), true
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
