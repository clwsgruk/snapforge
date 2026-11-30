// Package notification delivers dashboard work and deduplicated GitHub FYI comments.
package notification

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	errMissingNotificationDependencies = errors.New("GitHub and notification login are required")
	errInvalidNotificationCandidate    = errors.New("notification candidate is invalid")
	errParticipationPageLimit          = errors.New("participation exceeds the 100-page safety limit")
)

const commentCooldown = 24 * time.Hour

// GitHub provides reads and writes for participation-aware FYI comments.
type GitHub interface {
	Get(context.Context, string, any) error
	Do(context.Context, string, string, any) error
}

// Candidate identifies a newly observed issue or pull request.
type Candidate struct {
	Repository string
	Number     int
	Kind       string
	// RequireOpen rechecks the item's live state immediately before posting.
	RequireOpen bool
}

// Notifier adds a one-time FYI after the cooldown when observable participation is absent.
type Notifier struct {
	github GitHub
	login  string
	now    func() time.Time
}

// New returns a GitHub notifier for login, ignoring surrounding whitespace, case,
// and one optional leading @. Callers provide a valid GitHub username.
func New(github GitHub, login string) (*Notifier, error) {
	login = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(login), "@"))

	if github == nil || login == "" {
		return nil, errMissingNotificationDependencies
	}

	return &Notifier{github: github, login: login, now: time.Now}, nil
}

// Notify comments when the candidate is old enough and the target user has no observable participation.
func (n *Notifier) Notify(ctx context.Context, candidate Candidate) (bool, error) {
	if candidate.Repository == "" || candidate.Number <= 0 || candidate.Kind != "issue" && candidate.Kind != "pull-request" {
		return false, errInvalidNotificationCandidate
	}

	endpoint := fmt.Sprintf("repos/%s/issues/%d", candidate.Repository, candidate.Number)
	item := participationItem{}

	getErr := n.github.Get(ctx, endpoint, &item)
	if getErr != nil {
		return false, fmt.Errorf("read notification candidate: %w", getErr)
	}

	if item.CreatedAt.IsZero() || n.now().Before(item.CreatedAt.Add(commentCooldown)) {
		return false, nil
	}

	if item.includes(n.login) {
		return false, nil
	}

	participated, err := n.scanParticipation(ctx, endpoint+"/comments", func(path string) (int, bool, error) {
		var comments []participationComment

		getErr2 := n.github.Get(ctx, path, &comments)
		if getErr2 != nil {
			return 0, false, getErr2
		}

		for _, comment := range comments {
			if comment.includes(n.login) {
				return len(comments), true, nil
			}
		}

		return len(comments), false, nil
	})
	if err != nil {
		return false, fmt.Errorf("read notification comments: %w", err)
	}

	if participated {
		return false, nil
	}

	if candidate.Kind == "pull-request" {
		pull := fmt.Sprintf("repos/%s/pulls/%d", candidate.Repository, candidate.Number)
		// GitHub's requested-reviewers endpoint returns all users in one response;
		// unlike comments and reviews, it has no documented pagination contract.
		var reviewers struct {
			Users []user `json:"users"`
		}

		getErr3 := n.github.Get(ctx, pull+"/requested_reviewers", &reviewers)
		if getErr3 != nil {
			return false, fmt.Errorf("read requested reviewers: %w", getErr3)
		}

		for _, reviewer := range reviewers.Users {
			if strings.EqualFold(reviewer.Login, n.login) {
				return false, nil
			}
		}

		participated, err = n.scanParticipation(ctx, pull+"/reviews", func(path string) (int, bool, error) {
			var reviews []participationReview

			getErr4 := n.github.Get(ctx, path, &reviews)
			if getErr4 != nil {
				return 0, false, getErr4
			}

			for _, review := range reviews {
				if strings.EqualFold(review.User.Login, n.login) {
					return len(reviews), true, nil
				}
			}

			return len(reviews), false, nil
		})
		if err != nil {
			return false, fmt.Errorf("read pull request reviews: %w", err)
		}

		if participated {
			return false, nil
		}
	}

	if candidate.RequireOpen {
		open, err := n.stillOpen(ctx, candidate, endpoint)
		if err != nil || !open {
			return false, err
		}
	}

	body := map[string]string{"body": "FYI @" + n.login}

	doErr := n.github.Do(ctx, "POST", endpoint+"/comments", body)
	if doErr != nil {
		return false, fmt.Errorf("write FYI comment: %w", doErr)
	}

	return true, nil
}

func (n *Notifier) stillOpen(ctx context.Context, candidate Candidate, issueEndpoint string) (bool, error) {
	endpoint := issueEndpoint
	if candidate.Kind == "pull-request" {
		endpoint = fmt.Sprintf("repos/%s/pulls/%d", candidate.Repository, candidate.Number)
	}

	var target struct {
		State       string    `json:"state"`
		Merged      *bool     `json:"merged"`
		PullRequest *struct{} `json:"pull_request"`
	}

	if err := n.github.Get(ctx, endpoint, &target); err != nil {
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

// ObservedFYI verifies the exact comment body, author and time on a candidate
// after an uncertain submission. It only reads the target.
func (n *Notifier) ObservedFYI(ctx context.Context, candidate Candidate, after time.Time) (bool, error) {
	endpoint := fmt.Sprintf("repos/%s/issues/%d/comments", candidate.Repository, candidate.Number)

	return n.scanParticipation(ctx, endpoint, func(path string) (int, bool, error) {
		var comments []participationComment
		if err := n.github.Get(ctx, path, &comments); err != nil {
			return 0, false, err
		}

		for _, item := range comments {
			if strings.EqualFold(item.User.Login, n.login) && item.Body == "FYI @"+n.login && !item.CreatedAt.IsZero() && !item.CreatedAt.Before(after.Truncate(time.Second)) {
				return len(comments), true, nil
			}
		}

		return len(comments), false, nil
	})
}

// scanParticipation fails closed if bounded pagination cannot prove absence.
func (n *Notifier) scanParticipation(ctx context.Context, endpoint string, read func(string) (int, bool, error)) (bool, error) {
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

	return false, errParticipationPageLimit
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
type participationReview struct {
	User user `json:"user"`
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
