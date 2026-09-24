package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	snapcraftProject           = "snapcraft"
	minimumSnapcraftCleanupAge = 3 * time.Hour
)

var snapcraftInstanceName = regexp.MustCompile(`^snapcraft-[a-zA-Z0-9][a-zA-Z0-9-]*$`)

// SnapcraftCleanup reports stopped Snapcraft build instances removed by the runner.
type SnapcraftCleanup struct {
	Removed []string `json:"removed"`
	Skipped int      `json:"skipped"`
}

type cleanupRequest struct {
	OlderThan time.Time `json:"older_than"`
}

type lxdInstance struct {
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used_at"`
}

// CleanupSnapcraftContainers removes stopped build instances older than cutoff.
// Running instances and the reusable Snapcraft base image are always retained.
func (c *Client) CleanupSnapcraftContainers(ctx context.Context, cutoff time.Time) (SnapcraftCleanup, error) {
	var result SnapcraftCleanup

	err := c.post(ctx, "/v1/snapcraft-cleanup", cleanupRequest{OlderThan: cutoff}, &result)

	return result, err
}

func (s *server) snapcraftCleanup(writer http.ResponseWriter, request *http.Request) {
	var input cleanupRequest
	if !decodeRequest(writer, request, &input) {
		return
	}

	if input.OlderThan.IsZero() {
		writeFailure(writer, http.StatusBadRequest, "invalid cleanup cutoff")

		return
	}

	cutoff := input.OlderThan
	if maximumCutoff := time.Now().Add(-minimumSnapcraftCleanupAge); cutoff.After(maximumCutoff) {
		cutoff = maximumCutoff
	}

	result, err := cleanupSnapcraftContainers(request.Context(), cutoff)
	if err != nil {
		writeFailure(writer, http.StatusUnprocessableEntity, err.Error())

		return
	}

	writeResult(writer, result)
}

func cleanupSnapcraftContainers(ctx context.Context, cutoff time.Time) (SnapcraftCleanup, error) {
	output, err := exec.CommandContext(ctx, "lxc", "--project", snapcraftProject, "list", "--format", "json").Output()
	if err != nil {
		return SnapcraftCleanup{}, fmt.Errorf("list Snapcraft LXD instances: %w", err)
	}

	var instances []lxdInstance
	if err := json.Unmarshal(output, &instances); err != nil {
		return SnapcraftCleanup{}, fmt.Errorf("decode Snapcraft LXD instances: %w", err)
	}

	result := SnapcraftCleanup{Removed: []string{}}

	var deleteErrors []error

	for _, instance := range instances {
		if !staleSnapcraftInstance(instance, cutoff) {
			result.Skipped++

			continue
		}

		if output, err := exec.CommandContext(ctx, "lxc", "--project", snapcraftProject, "delete", instance.Name).CombinedOutput(); err != nil {
			deleteErrors = append(deleteErrors, fmt.Errorf("delete %s: %w: %s", instance.Name, err, strings.TrimSpace(string(output))))

			continue
		}

		result.Removed = append(result.Removed, instance.Name)
	}

	return result, errors.Join(deleteErrors...)
}

func staleSnapcraftInstance(instance lxdInstance, cutoff time.Time) bool {
	if !snapcraftInstanceName.MatchString(instance.Name) || instance.Status != "Stopped" || instance.Type != "container" || instance.CreatedAt.IsZero() {
		return false
	}

	return instance.CreatedAt.Before(cutoff) && (instance.LastUsed.IsZero() || instance.LastUsed.Before(cutoff))
}
