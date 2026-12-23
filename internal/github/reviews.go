package github

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

// reviewsQuery is the GraphQL query for fetching PR reviews with pagination.
const reviewsQuery = `
query($owner: String!, $repo: String!, $pr: Int!, $after: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) {
      headRefOid
      state
      isDraft
      mergeable
      mergeStateStatus
      reviewDecision
      baseRefName
      reviews(first: 100, after: $after) {
        nodes {
          id
          fullDatabaseId
          author {
            login
            __typename
          }
          state
          commit {
            oid
          }
          body
          submittedAt
        }
        pageInfo {
          hasNextPage
          endCursor
        }
      }
    }
  }
}
`

type reviewsResponse struct {
	Repository struct {
		PullRequest *struct {
			HeadRefOID     string `json:"headRefOid"`
			State          string `json:"state"`
			IsDraft        bool   `json:"isDraft"`
			Mergeable      string `json:"mergeable"`
			MergeState     string `json:"mergeStateStatus"`
			ReviewDecision string `json:"reviewDecision"`
			BaseRefName    string `json:"baseRefName"`
			Reviews        struct {
				Nodes    []reviewNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"reviews"`
		} `json:"pullRequest"`
	} `json:"repository"`
}

type reviewNode struct {
	ID         string `json:"id"`
	DatabaseID int64  `json:"fullDatabaseId,string"`
	Author     struct {
		Login    string `json:"login"`
		TypeName string `json:"__typename"`
	} `json:"author"`
	Commit struct {
		OID string `json:"oid"`
	} `json:"commit"`
	State       string `json:"state"`
	Body        string `json:"body"`
	SubmittedAt string `json:"submittedAt"`
}

// FetchReviews retrieves all reviews for a PR via GraphQL with pagination.
func (c *Client) FetchReviews(ctx context.Context, owner, repo string, pr int) ([]domain.Review, error) {
	reviews, _, err := c.fetchPRReviews(ctx, owner, repo, pr, false)
	return reviews, err
}

// FetchPRReviews retrieves review history and the PR's merge state.
func (c *Client) FetchPRReviews(ctx context.Context, owner, repo string, pr int) ([]domain.Review, domain.MergeInfo, error) {
	return c.fetchPRReviews(ctx, owner, repo, pr, true)
}

func (c *Client) fetchPRReviews(ctx context.Context, owner, repo string, pr int, assessMerge bool) ([]domain.Review, domain.MergeInfo, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	start := time.Now()
	slog.Debug("fetching reviews", "owner", owner, "repo", repo, "pr", pr)

	var allNodes []reviewNode
	var cursor *string
	var info domain.MergeInfo
	var baseRefName string
	retriedUnknown := false
	restarted := false

	for {
		vars := map[string]interface{}{
			"owner": owner,
			"repo":  repo,
			"pr":    pr,
			"after": cursor,
		}

		var resp reviewsResponse
		if err := doWithRetry(func() error {
			return c.gql.DoWithContext(ctx, reviewsQuery, vars, &resp)
		}); err != nil {
			return nil, info, classifyWithContext(err, "pull request", fmt.Sprintf("PR #%d in %s/%s", pr, owner, repo))
		}

		if resp.Repository.PullRequest == nil {
			return nil, info, &NotFoundError{
				Resource: "pull request",
				Detail:   fmt.Sprintf("PR #%d in %s/%s", pr, owner, repo),
			}
		}

		pull := resp.Repository.PullRequest
		if cursor != nil && pull.HeadRefOID != info.HeadSHA {
			if restarted {
				return nil, info, fmt.Errorf("pull request #%d head changed twice while fetching reviews", pr)
			}
			allNodes, cursor, restarted = nil, nil, true
			continue
		}
		if cursor == nil {
			info = domain.MergeInfo{
				HeadSHA: pull.HeadRefOID, State: pull.State, IsDraft: pull.IsDraft,
				Mergeable: pull.Mergeable, MergeState: pull.MergeState, ReviewDecision: pull.ReviewDecision,
			}
			baseRefName = pull.BaseRefName
			if assessMerge && !retriedUnknown && pull.State == "OPEN" &&
				(pull.Mergeable == "UNKNOWN" || pull.MergeState == "UNKNOWN") {
				retriedUnknown = true
				select {
				case <-ctx.Done():
					return nil, info, ctx.Err()
				case <-time.After(time.Second):
				}
				continue
			}
		}
		allNodes = append(allNodes, resp.Repository.PullRequest.Reviews.Nodes...)

		if !resp.Repository.PullRequest.Reviews.PageInfo.HasNextPage {
			break
		}
		cursor = &resp.Repository.PullRequest.Reviews.PageInfo.EndCursor
	}

	slog.Debug("fetched reviews", "count", len(allNodes), "duration", time.Since(start))

	if assessMerge && info.MergeState == "BEHIND" {
		info.BasePolicyUnknown = baseRefName == ""
		if baseRefName != "" {
			strict, err := c.baseRequiresUpToDate(ctx, owner, repo, baseRefName)
			info.RequiresUpToDate = strict
			if err != nil {
				slog.Debug("base branch policy unavailable", "branch", baseRefName, "error", err)
				info.BasePolicyUnknown = true
			}
		}
	}
	reviews, err := mapReviewsToDomain(allNodes, info.HeadSHA)
	return reviews, info, err
}

const classicProtectionQuery = `
query($owner: String!, $repo: String!, $ref: String!) {
  repository(owner: $owner, name: $repo) {
    ref(qualifiedName: $ref) {
      branchProtectionRule { requiresStatusChecks requiresStrictStatusChecks }
    }
  }
}
`

func (c *Client) baseRequiresUpToDate(ctx context.Context, owner, repo, branch string) (bool, error) {
	strict, err := c.rulesRequireUpToDate(ctx, owner, repo, branch)
	if strict || err != nil {
		return strict, err
	}
	var resp struct {
		Repository struct {
			Ref *struct {
				BranchProtectionRule struct {
					RequiresStatusChecks       bool `json:"requiresStatusChecks"`
					RequiresStrictStatusChecks bool `json:"requiresStrictStatusChecks"`
				} `json:"branchProtectionRule"`
			} `json:"ref"`
		} `json:"repository"`
	}
	vars := map[string]any{"owner": owner, "repo": repo, "ref": "refs/heads/" + branch}
	if err := doWithRetry(func() error {
		return c.gql.DoWithContext(ctx, classicProtectionQuery, vars, &resp)
	}); err != nil {
		return false, classifyError(err)
	}
	if resp.Repository.Ref == nil {
		return false, fmt.Errorf("base branch %q unavailable", branch)
	}
	rule := resp.Repository.Ref.BranchProtectionRule
	return rule.RequiresStatusChecks && rule.RequiresStrictStatusChecks, nil
}

func (c *Client) rulesRequireUpToDate(ctx context.Context, owner, repo, branch string) (bool, error) {
	path := fmt.Sprintf("repos/%s/%s/rules/branches/%s", owner, repo, url.PathEscape(branch))
	const defaultPageSize = 30 // GitHub's Get rules for a branch endpoint.
	for page := 1; ; page++ {
		pagePath := path
		if page > 1 {
			pagePath = fmt.Sprintf("%s?page=%d", path, page)
		}
		var rules []struct {
			Type       string `json:"type"`
			Parameters struct {
				Strict bool       `json:"strict_required_status_checks_policy"`
				Checks []struct{} `json:"required_status_checks"`
			} `json:"parameters"`
		}
		if err := doWithRetry(func() error {
			return c.rest.DoWithContext(ctx, "GET", pagePath, nil, &rules)
		}); err != nil {
			return false, classifyError(err)
		}
		for _, rule := range rules {
			if rule.Type == "required_status_checks" && rule.Parameters.Strict && len(rule.Parameters.Checks) > 0 {
				return true, nil
			}
		}
		if len(rules) < defaultPageSize {
			return false, nil
		}
	}
}

// mapReviewsToDomain converts GraphQL review nodes to domain Review types.
func mapReviewsToDomain(nodes []reviewNode, headRefOID string) ([]domain.Review, error) {
	reviews := make([]domain.Review, 0, len(nodes))
	for _, n := range nodes {
		var submittedAt time.Time
		if n.SubmittedAt != "" {
			t, err := time.Parse(time.RFC3339, n.SubmittedAt)
			if err != nil {
				return nil, fmt.Errorf("parse review time %q: %w", n.SubmittedAt, err)
			}
			submittedAt = t
		}

		reviews = append(reviews, domain.Review{
			ID:          n.ID,
			DatabaseID:  n.DatabaseID,
			Author:      n.Author.Login,
			AuthorType:  n.Author.TypeName,
			IsBot:       domain.IsBot(n.Author.TypeName, n.Author.Login),
			State:       domain.ReviewState(n.State),
			CommitID:    n.Commit.OID,
			IsStale:     n.Commit.OID != "" && headRefOID != "" && n.Commit.OID != headRefOID,
			Body:        n.Body,
			SubmittedAt: submittedAt,
		})
	}
	return reviews, nil
}
