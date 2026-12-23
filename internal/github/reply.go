package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

// replyResponse represents the REST API response for a review comment reply.
type replyResponse struct {
	ID        int64     `json:"id"`
	NodeID    string    `json:"node_id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
}

// replyTargetQuery looks up a thread's root comment. A reply's replyTo is the
// root, so one comment is enough whichever one GitHub returns first.
const replyTargetQuery = `
query($owner: String!, $repo: String!, $pr: Int!, $threadId: ID!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) { id }
  }
  node(id: $threadId) {
    ... on PullRequestReviewThread {
      viewerCanReply
      pullRequest { id }
      comments(first: 1) {
        nodes {
          fullDatabaseId
          replyTo {
            fullDatabaseId
            replyTo { id }
          }
        }
      }
    }
  }
}
`

type replyTargetResponse struct {
	Repository struct {
		PullRequest struct {
			ID string `json:"id"`
		} `json:"pullRequest"`
	} `json:"repository"`
	Node struct {
		ViewerCanReply bool `json:"viewerCanReply"`
		PullRequest    struct {
			ID string `json:"id"`
		} `json:"pullRequest"`
		Comments struct {
			Nodes []struct {
				DatabaseID int64 `json:"fullDatabaseId,string"`
				ReplyTo    *struct {
					DatabaseID int64     `json:"fullDatabaseId,string"`
					ReplyTo    *struct{} `json:"replyTo"`
				} `json:"replyTo"`
			} `json:"nodes"`
		} `json:"comments"`
	} `json:"node"`
}

// ReplyToThread posts a reply to the thread's root comment, the only target
// GitHub's REST API documents as supported.
func (c *Client) ReplyToThread(ctx context.Context, owner, repo string, pr int, threadID, body string) (*domain.ReplyResult, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	start := time.Now()
	slog.Debug("posting reply", "owner", owner, "repo", repo, "pr", pr, "threadID", threadID, "bodyLen", len(body))

	rootID, err := c.findReplyTarget(ctx, owner, repo, pr, threadID)
	if err != nil {
		return nil, err
	}

	reqBody := struct {
		Body string `json:"body"`
	}{Body: body}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("reply: encode body: %w", err)
	}

	endpoint := fmt.Sprintf("repos/%s/%s/pulls/%d/comments/%d/replies", owner, repo, pr, rootID)

	// No doWithRetry: GitHub can save the reply and still answer 5xx, and a
	// second POST would then post it twice.
	var resp replyResponse
	if err := c.rest.DoWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded), &resp); err != nil {
		return nil, classifyReplyError(err, owner, repo, pr, rootID)
	}

	slog.Debug("posted reply", "threadID", threadID, "commentID", resp.ID, "url", resp.HTMLURL, "duration", time.Since(start))

	return &domain.ReplyResult{
		ThreadID:  threadID,
		CommentID: resp.ID,
		URL:       resp.HTMLURL,
		Body:      resp.Body,
		CreatedAt: resp.CreatedAt,
	}, nil
}

// findReplyTarget returns the database id of the thread's root comment, after
// checking that the thread is on this PR and open to the viewer.
func (c *Client) findReplyTarget(ctx context.Context, owner, repo string, pr int, threadID string) (int64, error) {
	vars := map[string]interface{}{"owner": owner, "repo": repo, "pr": pr, "threadId": threadID}

	notFound := fmt.Errorf("reply: thread %s not found on PR #%d; --thread takes threads[].id (PRRT_...) from `gh ghent comments --pr %d --format json`", threadID, pr, pr)

	var resp replyTargetResponse
	if err := doWithRetry(func() error {
		return c.gql.DoWithContext(ctx, replyTargetQuery, vars, &resp)
	}); err != nil {
		var gqlErr *api.GraphQLError
		if errors.As(err, &gqlErr) && gqlErr.Match("NOT_FOUND", "node") {
			return 0, notFound
		}
		return 0, classifyWithContext(err, "pull request", fmt.Sprintf("PR #%d in %s/%s", pr, owner, repo))
	}

	thread := resp.Node
	if thread.PullRequest.ID != resp.Repository.PullRequest.ID {
		return 0, notFound
	}
	if !thread.ViewerCanReply {
		return 0, fmt.Errorf("reply: you cannot reply to thread %s; check that the conversation is not locked and that the token can write to pull requests", threadID)
	}

	for _, comment := range thread.Comments.Nodes {
		if comment.ReplyTo == nil {
			return comment.DatabaseID, nil
		}
		if comment.ReplyTo.ReplyTo == nil {
			return comment.ReplyTo.DatabaseID, nil
		}
	}
	return 0, fmt.Errorf("reply: thread %s has no root comment to reply to", threadID)
}

// classifyReplyError says whether a failed reply may still have been posted.
// Only a 4xx proves that it was not.
func classifyReplyError(err error, owner, repo string, pr int, rootID int64) error {
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode < 400 || httpErr.StatusCode >= 500 {
		return fmt.Errorf("reply: GitHub's answer was unclear and the reply may have been posted; before trying again, look for it with "+
			"`gh api repos/%s/%s/pulls/%d/comments --paginate --jq '.[] | select(.in_reply_to_id == %d) | {html_url, body}'`: %w",
			owner, repo, pr, rootID, err)
	}
	if strings.Contains(httpErr.Message, "one pending review") {
		return fmt.Errorf("reply: not posted: this account has an unsubmitted (pending) review on PR #%d, and GitHub refuses replies until it is submitted or discarded. It may hold someone's draft comments, so ask before doing either: %w", pr, err)
	}
	return classifyWithContext(err, "comment", fmt.Sprintf("root comment %d", rootID))
}
