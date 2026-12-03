package databranch

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	automaticRepairID = regexp.MustCompile(`^op-repair-auto-[0-9a-f]{32}$`)
	pullRequestLink   = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*$`)
)

// DeferredRepair identifies an automatic repair already being handled by an upstream PR.
type DeferredRepair struct {
	OperationID string `json:"operation_id"`
	PullRequest string `json:"pull_request"`
}

func (d DeferredRepair) valid() bool {
	return automaticRepairID.MatchString(d.OperationID) && pullRequestLink.MatchString(d.PullRequest)
}

// ParseDeferredRepair reads the optional operation=PR setting from the protected planner.
func ParseDeferredRepair(value string) (*DeferredRepair, error) {
	if value == "" {
		return nil, nil
	}

	id, link, _ := strings.Cut(value, "=")

	d := DeferredRepair{OperationID: id, PullRequest: link}
	if !d.valid() {
		return nil, fmt.Errorf("%w: expected automatic repair operation ID and GitHub pull request URL joined by =", ErrInvalidRecord)
	}

	return &d, nil
}

// ObservedOpen matches the specific operation and upstream PR in this complete repository scan.
func (d *DeferredRepair) ObservedOpen(id, repository string, pulls []observation.PullRequest) bool {
	if d == nil || d.OperationID != id {
		return false
	}

	return slices.ContainsFunc(pulls, func(pr observation.PullRequest) bool {
		return pr.Repository == repository && pr.URL == d.PullRequest && pr.URL == "https://github.com/"+repository+"/pull/"+strconv.Itoa(pr.Number)
	})
}
