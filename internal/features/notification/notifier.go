// Package notification delivers dashboard work and deduplicated GitHub FYI comments.
package notification

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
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
}

// Notifier adds a one-time FYI after the cooldown when observable participation is absent.
type Notifier struct {
	github GitHub
	login  string
	now    func() time.Time
}

// New returns a GitHub notifier for login.
func New(github GitHub, login string) (*Notifier, error) {
	if github == nil || strings.TrimSpace(login) == "" {
		return nil, errors.New("GitHub and notification login are required")
	}
	return &Notifier{github: github, login: strings.TrimPrefix(strings.ToLower(login), "@"), now: time.Now}, nil
}

// Notify comments when the candidate is old enough and the target user has no observable participation.
func (n *Notifier) Notify(ctx context.Context, candidate Candidate) (bool, error) {
	if candidate.Repository == "" || candidate.Number <= 0 || candidate.Kind != "issue" && candidate.Kind != "pull-request" {
		return false, errors.New("notification candidate is invalid")
	}
	endpoint := fmt.Sprintf("repos/%s/issues/%d", candidate.Repository, candidate.Number)
	item := participationItem{}
	if err := n.github.Get(ctx, endpoint, &item); err != nil {
		return false, fmt.Errorf("read notification candidate: %w", err)
	}
	if item.CreatedAt.IsZero() || n.now().Before(item.CreatedAt.Add(commentCooldown)) {
		return false, nil
	}
	if item.includes(n.login) {
		return false, nil
	}
	comments := []participationComment{}
	if err := n.github.Get(ctx, endpoint+"/comments?per_page=100", &comments); err != nil {
		return false, fmt.Errorf("read notification comments: %w", err)
	}
	for _, comment := range comments {
		if comment.includes(n.login) {
			return false, nil
		}
	}
	if candidate.Kind == "pull-request" {
		var reviewers struct {
			Users []user `json:"users"`
		}
		if err := n.github.Get(ctx, fmt.Sprintf("repos/%s/pulls/%d/requested_reviewers", candidate.Repository, candidate.Number), &reviewers); err != nil {
			return false, fmt.Errorf("read requested reviewers: %w", err)
		}
		for _, reviewer := range reviewers.Users {
			if strings.EqualFold(reviewer.Login, n.login) {
				return false, nil
			}
		}
		reviews := []participationReview{}
		if err := n.github.Get(ctx, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", candidate.Repository, candidate.Number), &reviews); err != nil {
			return false, fmt.Errorf("read pull request reviews: %w", err)
		}
		for _, review := range reviews {
			if strings.EqualFold(review.User.Login, n.login) {
				return false, nil
			}
		}
	}
	body := map[string]string{"body": "FYI @" + n.login}
	if err := n.github.Do(ctx, "POST", endpoint+"/comments", body); err != nil {
		return false, fmt.Errorf("write FYI comment: %w", err)
	}
	return true, nil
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
	User user   `json:"user"`
	Body string `json:"body"`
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
	return strings.Contains(strings.ToLower(body), "@"+strings.ToLower(login))
}
