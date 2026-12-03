package notification

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	// ErrPageLimit means the bounded conversation scan could not establish absence.
	ErrPageLimit = errors.New("participation exceeds the 100-page safety limit")
	// ErrInvalidCandidate identifies an incomplete issue or pull request binding.
	ErrInvalidCandidate = errors.New("notification candidate is invalid")
)

// Eligible checks the cooldown, prior recipient mentions and participation by
// the operator or posting account. A read failure cannot establish eligibility.
func Eligible(ctx context.Context, github Reader, candidate Candidate, login string, now time.Time) (bool, error) {
	if github == nil || login == "" || candidate.Repository == "" || candidate.Number <= 0 || candidate.Kind != "issue" && candidate.Kind != "pull-request" {
		return false, ErrInvalidCandidate
	}

	endpoint := fmt.Sprintf("repos/%s/issues/%d", candidate.Repository, candidate.Number)
	item := participationItem{}

	getErr := github.Get(ctx, endpoint, &item)
	if getErr != nil {
		return false, fmt.Errorf("read notification candidate: %w", getErr)
	}

	if item.CreatedAt.IsZero() || now.Before(item.CreatedAt.Add(operation.FYICooldown)) {
		return false, nil
	}

	if item.includes(login) || item.includes(operation.OperatorActor) || item.includes(authorLogin) {
		return false, nil
	}

	participated, err := commentsInclude(ctx, github, endpoint+"/comments", login)
	if err != nil || participated {
		return false, err
	}

	if candidate.Kind == "pull-request" {
		pull := fmt.Sprintf("repos/%s/pulls/%d", candidate.Repository, candidate.Number)

		participated, err = reviewParticipation(ctx, github, pull, login)
		if err != nil || participated {
			return false, err
		}
	}

	if candidate.RequireOpen {
		open, err := stillOpen(ctx, github, candidate, endpoint)
		if err != nil || !open {
			return false, err
		}
	}

	return true, nil
}

func commentsInclude(ctx context.Context, github Reader, endpoint, login string) (bool, error) {
	matched, err := scanParticipation(ctx, endpoint, func(path string) (int, bool, error) {
		var comments []participationComment
		if err := github.Get(ctx, path, &comments); err != nil {
			return 0, false, err
		}

		return len(comments), slices.ContainsFunc(comments, func(c participationComment) bool {
			return c.includes(login) || c.includes(operation.OperatorActor) || c.includes(authorLogin)
		}), nil
	})
	if err != nil {
		return false, fmt.Errorf("read notification conversation: %w", err)
	}

	return matched, nil
}

func reviewParticipation(ctx context.Context, github Reader, pull, login string) (bool, error) {
	// The requested-reviewers endpoint returns users and teams in a single response.
	var reviewers struct {
		Users []user                  `json:"users"`
		Teams []struct{ Slug string } `json:"teams"`
	}
	if err := github.Get(ctx, pull+"/requested_reviewers", &reviewers); err != nil {
		return false, fmt.Errorf("read requested reviewers: %w", err)
	}

	if slices.ContainsFunc(reviewers.Users, func(u user) bool { return accountMatches(u.Login, login) }) {
		return true, nil
	}

	_, team, isTeam := strings.Cut(login, "/")
	for _, requested := range reviewers.Teams {
		if isTeam && strings.EqualFold(team, requested.Slug) {
			return true, nil
		}
	}

	participated, err := commentsInclude(ctx, github, pull+"/reviews", login)
	if err != nil || participated {
		return participated, err
	}

	return commentsInclude(ctx, github, pull+"/comments", login)
}

func accountMatches(actor, login string) bool {
	return strings.EqualFold(actor, login) || strings.EqualFold(actor, operation.OperatorActor) || strings.EqualFold(actor, authorLogin)
}

func stillOpen(ctx context.Context, github Reader, candidate Candidate, issueEndpoint string) (bool, error) {
	endpoint := issueEndpoint
	if candidate.Kind == "pull-request" {
		endpoint = fmt.Sprintf("repos/%s/pulls/%d", candidate.Repository, candidate.Number)
	}

	var target struct {
		State       string    `json:"state"`
		Merged      *bool     `json:"merged"`
		PullRequest *struct{} `json:"pull_request"`
	}

	if err := github.Get(ctx, endpoint, &target); err != nil {
		return false, fmt.Errorf("recheck live FYI target state: %w", err)
	}

	if target.State != "open" {
		return false, nil
	}

	if candidate.Kind == "pull-request" {
		return target.Merged != nil && !*target.Merged, nil
	}

	return target.PullRequest == nil, nil
}

// scanParticipation fails closed if bounded pagination cannot prove absence.
func scanParticipation(ctx context.Context, endpoint string, read func(string) (int, bool, error)) (bool, error) {
	const maxPages = 100
	for page := 1; page <= maxPages; page++ {
		errErr := ctx.Err()
		if errErr != nil {
			return false, errErr
		}

		path := endpoint + "?per_page=100"
		if page > 1 {
			path += fmt.Sprintf("&page=%d", page)
		}

		count, participated, err := read(path)
		if err != nil || participated {
			return participated, err
		}

		if count < 100 {
			return false, nil
		}
	}

	return false, ErrPageLimit
}

type user struct {
	Login string `json:"login"`
}
type participationItem struct {
	User      user      `json:"user"`
	Body      string    `json:"body"`
	Assignees []user    `json:"assignees"`
	CreatedAt time.Time `json:"created_at"`
}
type participationComment struct {
	User      user      `json:"user"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

func (i participationItem) includes(login string) bool {
	if strings.EqualFold(i.User.Login, login) || mentions(i.Body, login) {
		return true
	}

	for _, assignee := range i.Assignees {
		if strings.EqualFold(assignee.Login, login) {
			return true
		}
	}

	return false
}

func (c participationComment) includes(login string) bool {
	return strings.EqualFold(c.User.Login, login) || mentions(c.Body, login)
}

func mentions(body, login string) bool {
	if login == "" {
		return false
	}

	body = strings.ToLower(body)
	mention := "@" + strings.ToLower(login)

	// Treat punctuation as a delimiter, but exclude username continuations,
	// embedded email addresses and repeated @ sequences. A dot can precede an
	// email address's @, while a dot after a mention can end a sentence.
	for offset := 0; offset < len(body); {
		match := strings.Index(body[offset:], mention)
		if match < 0 {
			return false
		}

		start := offset + match
		end := start + len(mention)
		validStart := start == 0 || !mentionTokenCharacter(body[start-1]) && body[start-1] != '.'
		validEnd := end == len(body) || !mentionTokenCharacter(body[end])

		if validStart && validEnd {
			return true
		}

		offset = end
	}

	return false
}

func mentionTokenCharacter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '@'
}
