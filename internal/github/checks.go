package github

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

// checkRunsResponse represents the REST API response for listing check runs.
type checkRunsResponse struct {
	TotalCount int            `json:"total_count"`
	CheckRuns  []checkRunNode `json:"check_runs"`
}

type checkRunNode struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Status         string  `json:"status"`
	Conclusion     *string `json:"conclusion"` // null when not completed
	StartedAt      string  `json:"started_at"`
	CompletedAt    *string `json:"completed_at"` // null when not completed
	HTMLURL        string  `json:"html_url"`
	isCommitStatus bool
	Output         struct {
		AnnotationsCount int `json:"annotations_count"`
	} `json:"output"`
}

type annotationNode struct {
	Path            string `json:"path"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	AnnotationLevel string `json:"annotation_level"`
	Title           string `json:"title"`
	Message         string `json:"message"`
}

// fetchHeadSHA resolves a PR number to its HEAD commit SHA via REST.
func (c *Client) fetchHeadSHA(ctx context.Context, owner, repo string, pr int) (string, error) {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr)
	var resp struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := doWithRetry(func() error {
		return c.rest.DoWithContext(ctx, "GET", path, nil, &resp)
	}); err != nil {
		return "", classifyWithContext(err, "pull request", fmt.Sprintf("PR #%d in %s/%s", pr, owner, repo))
	}
	return resp.Head.SHA, nil
}

// fetchCheckRuns retrieves all check runs for a commit SHA, paginating through results.
func (c *Client) fetchCheckRuns(ctx context.Context, owner, repo, ref string) ([]checkRunNode, error) {
	var allRuns []checkRunNode
	page := 1
	for {
		path := fmt.Sprintf("repos/%s/%s/commits/%s/check-runs?per_page=100&page=%d", owner, repo, ref, page)
		var resp checkRunsResponse
		if err := doWithRetry(func() error {
			return c.rest.DoWithContext(ctx, "GET", path, nil, &resp)
		}); err != nil {
			return nil, classifyError(err)
		}
		allRuns = append(allRuns, resp.CheckRuns...)
		if len(allRuns) >= resp.TotalCount {
			break
		}
		page++
	}
	return allRuns, nil
}

// fetchAnnotations retrieves annotations for a single check run.
func (c *Client) fetchAnnotations(ctx context.Context, owner, repo string, checkRunID int64) ([]annotationNode, error) {
	path := fmt.Sprintf("repos/%s/%s/check-runs/%d/annotations", owner, repo, checkRunID)
	var resp []annotationNode
	if err := c.rest.DoWithContext(ctx, "GET", path, nil, &resp); err != nil {
		return nil, fmt.Errorf("list annotations for check %d: %w", checkRunID, err)
	}
	return resp, nil
}

// FetchChecks retrieves all check runs for a PR, fetches annotations for
// failed checks, and aggregates the overall status.
func (c *Client) FetchChecks(ctx context.Context, owner, repo string, pr int) (*domain.ChecksResult, error) {
	return c.fetchChecks(ctx, owner, repo, pr, false)
}

// FetchChecksBeforeReview leaves pending CodeRabbit statuses to the review monitor.
func (c *Client) FetchChecksBeforeReview(ctx context.Context, owner, repo string, pr int) (*domain.ChecksResult, error) {
	return c.fetchChecks(ctx, owner, repo, pr, true)
}

func (c *Client) fetchChecks(ctx context.Context, owner, repo string, pr int, beforeReview bool) (*domain.ChecksResult, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	start := time.Now()
	slog.Debug("fetching checks", "owner", owner, "repo", repo, "pr", pr)

	sha, err := c.fetchHeadSHA(ctx, owner, repo, pr)
	if err != nil {
		return nil, err
	}
	slog.Debug("resolved head SHA", "sha", sha)

	runs, err := c.fetchCheckRuns(ctx, owner, repo, sha)
	var denied *PermissionError
	if errors.As(err, &denied) {
		// Fine-grained tokens have no Checks permission to grant, so on private
		// repos check runs are unreadable. Actions jobs and commit statuses are.
		slog.Debug("check runs denied, falling back to Actions jobs and commit statuses", "reason", denied.Message)
		return c.fetchChecksFallback(ctx, owner, repo, pr, sha, denied, beforeReview)
	}
	if err != nil {
		return nil, err
	}
	slog.Debug("fetched check runs", "count", len(runs), "duration", time.Since(start))

	statuses, err := c.fetchCommitStatuses(ctx, owner, repo, sha)
	if err != nil && !errors.As(err, &denied) {
		return nil, fmt.Errorf("fetch commit statuses: %w", err)
	}
	result, mapErr := mapChecksToDomain(ctx, c, owner, repo, pr, sha, append(runs, statusesForCheckWatch(statuses, beforeReview)...))
	if mapErr != nil {
		return nil, mapErr
	}
	if err != nil {
		result.Fallback = fmt.Sprintf("commit statuses are not readable with this token (403: %s); only check runs are included", denied.Message)
	}
	return result, nil
}

func statusesForCheckWatch(statuses []checkRunNode, beforeReview bool) []checkRunNode {
	if !beforeReview {
		return statuses
	}
	return slices.DeleteFunc(statuses, func(status checkRunNode) bool {
		return strings.EqualFold(status.Name, "CodeRabbit") && status.Status == "in_progress"
	})
}

// mapChecksToDomain converts REST check run nodes to a domain ChecksResult,
// fetching annotations for failed checks.
func mapChecksToDomain(ctx context.Context, c *Client, owner, repo string, pr int, sha string, runs []checkRunNode) (*domain.ChecksResult, error) {
	checks := make([]domain.CheckRun, 0, len(runs))
	var statuses []domain.OverallStatus
	var passCount, failCount, pendingCount int

	for _, run := range runs {
		check := domain.CheckRun{
			ID:             run.ID,
			Name:           run.Name,
			Status:         run.Status,
			HTMLURL:        run.HTMLURL,
			IsCommitStatus: run.isCommitStatus,
		}

		if run.Conclusion != nil {
			check.Conclusion = *run.Conclusion
		}
		if run.StartedAt != "" {
			t, err := time.Parse(time.RFC3339, run.StartedAt)
			if err != nil {
				return nil, fmt.Errorf("parse started_at for check %q: %w", run.Name, err)
			}
			check.StartedAt = t
		}
		if run.CompletedAt != nil && *run.CompletedAt != "" {
			t, err := time.Parse(time.RFC3339, *run.CompletedAt)
			if err != nil {
				return nil, fmt.Errorf("parse completed_at for check %q: %w", run.Name, err)
			}
			check.CompletedAt = t
		}

		status := classifyCheckStatus(run.Status, check.Conclusion)
		statuses = append(statuses, status)

		switch status {
		case domain.StatusPass:
			passCount++
		case domain.StatusFail:
			failCount++
		case domain.StatusPending:
			pendingCount++
		}

		// Fetch annotations for failed checks that have annotations.
		// Graceful degradation: if annotation fetch fails, continue without them.
		if status == domain.StatusFail && run.Output.AnnotationsCount > 0 {
			annots, annotErr := c.fetchAnnotations(ctx, owner, repo, run.ID)
			if annotErr != nil {
				slog.Debug("annotation fetch failed, continuing", "checkID", run.ID, "error", annotErr)
			} else {
				for _, a := range annots {
					check.Annotations = append(check.Annotations, domain.Annotation{
						Path:            a.Path,
						StartLine:       a.StartLine,
						EndLine:         a.EndLine,
						AnnotationLevel: a.AnnotationLevel,
						Title:           a.Title,
						Message:         a.Message,
					})
				}
			}
		}

		checks = append(checks, check)
	}

	return &domain.ChecksResult{
		PRNumber:      pr,
		HeadSHA:       sha,
		OverallStatus: domain.AggregateStatus(statuses),
		Checks:        checks,
		PassCount:     passCount,
		FailCount:     failCount,
		PendingCount:  pendingCount,
	}, nil
}

// classifyCheckStatus maps a check run's status and conclusion to an OverallStatus.
func classifyCheckStatus(status, conclusion string) domain.OverallStatus {
	if status != "completed" {
		return domain.StatusPending
	}
	switch conclusion {
	case "success", "neutral", "skipped":
		return domain.StatusPass
	case "failure", "timed_out", "action_required", "startup_failure", "stale":
		return domain.StatusFail
	case "cancelled":
		return domain.StatusFail
	default:
		return domain.StatusPending
	}
}
