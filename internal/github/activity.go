package github

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/indrasvat/gh-ghent/internal/domain"
)

// activityProbeQuery fetches minimal metadata for review settlement fingerprinting.
// Inline comments contribute timestamps. Top-level bodies carry the Codex state marker.
//
// Uses updatedAt on the last comment (not just createdAt) to detect comment edits.
const activityProbeQuery = `
query($owner: String!, $repo: String!, $pr: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) {
      headRefOid
      body
      updatedAt
      lastEditedAt
      editor {
        __typename
        login
      }
      reviewDecision
      comments(last: 100) {
        nodes { body author { login __typename } }
        pageInfo { hasPreviousPage startCursor }
      }
      commits(last: 1) {
        nodes { commit { oid status { context(name: "CodeRabbit") { state } } } }
      }
      reactionGroups {
        content
        reactors {
          totalCount
        }
      }
      eyesReactions: reactions(content: EYES, first: 100) {
        nodes {
          user {
            __typename
            login
          }
        }
      }
      thumbsUpReactions: reactions(content: THUMBS_UP, first: 100) {
        nodes {
          user {
            __typename
            login
          }
        }
      }
      reviewThreads(first: 100) {
        totalCount
        nodes {
          id
          isResolved
          comments(last: 1) {
            nodes {
              createdAt
              updatedAt
            }
          }
        }
      }
      reviews(first: 50) {
        totalCount
        nodes {
          id
          state
          submittedAt
        }
      }
      latestReviews(first: 10) {
        nodes {
          id
          state
          submittedAt
        }
      }
    }
  }
}
`

type activityResponse struct {
	Repository struct {
		PullRequest *struct {
			HeadRefOid   string  `json:"headRefOid"`
			Body         string  `json:"body"`
			UpdatedAt    string  `json:"updatedAt"`
			LastEditedAt *string `json:"lastEditedAt"`
			Editor       *struct {
				TypeName string `json:"__typename"`
				Login    string `json:"login"`
			} `json:"editor"`
			ReviewDecision string           `json:"reviewDecision"`
			Comments       activityComments `json:"comments"`
			Commits        struct {
				Nodes []struct {
					Commit struct {
						OID    string `json:"oid"`
						Status struct {
							Context struct {
								State string `json:"state"`
							} `json:"context"`
						} `json:"status"`
					} `json:"commit"`
				} `json:"nodes"`
			} `json:"commits"`
			ReactionGroups []struct {
				Content  string `json:"content"`
				Reactors struct {
					TotalCount int `json:"totalCount"`
				} `json:"reactors"`
			} `json:"reactionGroups"`
			EyesReactions     reactionConnection `json:"eyesReactions"`
			ThumbsUpReactions reactionConnection `json:"thumbsUpReactions"`
			ReviewThreads     struct {
				TotalCount int `json:"totalCount"`
				Nodes      []struct {
					ID         string `json:"id"`
					IsResolved bool   `json:"isResolved"`
					Comments   struct {
						Nodes []struct {
							CreatedAt string `json:"createdAt"`
							UpdatedAt string `json:"updatedAt"`
						} `json:"nodes"`
					} `json:"comments"`
				} `json:"nodes"`
			} `json:"reviewThreads"`
			Reviews struct {
				TotalCount int `json:"totalCount"`
				Nodes      []struct {
					ID          string `json:"id"`
					State       string `json:"state"`
					SubmittedAt string `json:"submittedAt"`
				} `json:"nodes"`
			} `json:"reviews"`
			LatestReviews struct {
				Nodes []struct {
					ID          string `json:"id"`
					State       string `json:"state"`
					SubmittedAt string `json:"submittedAt"`
				} `json:"nodes"`
			} `json:"latestReviews"`
		} `json:"pullRequest"`
	} `json:"repository"`
}

type activityComments struct {
	Nodes []struct {
		Body   string `json:"body"`
		Author struct {
			Login    string `json:"login"`
			TypeName string `json:"__typename"`
		} `json:"author"`
	} `json:"nodes"`
	PageInfo struct {
		HasPreviousPage bool   `json:"hasPreviousPage"`
		StartCursor     string `json:"startCursor"`
	} `json:"pageInfo"`
}

const olderActivityCommentsQuery = `
query($owner: String!, $repo: String!, $pr: Int!, $before: String!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $pr) {
      comments(last: 100, before: $before) {
        nodes { body author { login __typename } }
        pageInfo { hasPreviousPage startCursor }
      }
    }
  }
}
`

func (c *Client) codexReviewer(ctx context.Context, vars map[string]any, comments activityComments) (domain.ReviewerState, bool, error) {
	for {
		for i := len(comments.Nodes) - 1; i >= 0; i-- {
			comment := comments.Nodes[i]
			if isCodexBotEditor(comment.Author.TypeName, comment.Author.Login) {
				if reviewer, ok := parseCodexReviewer(comment.Body); ok {
					return reviewer, true, nil
				}
			}
		}
		if !comments.PageInfo.HasPreviousPage {
			return domain.ReviewerState{}, false, nil
		}
		vars["before"] = comments.PageInfo.StartCursor
		var resp activityResponse
		if err := doWithRetry(func() error {
			return c.gql.DoWithContext(ctx, olderActivityCommentsQuery, vars, &resp)
		}); err != nil {
			return domain.ReviewerState{}, false, fmt.Errorf("probe Codex review state: %w", classifyError(err))
		}
		if resp.Repository.PullRequest == nil {
			return domain.ReviewerState{}, false, fmt.Errorf("probe Codex review state: pull request not found")
		}
		comments = resp.Repository.PullRequest.Comments
	}
}

func parseCodexReviewer(body string) (domain.ReviewerState, bool) {
	_, payload, present := strings.Cut(body, "<!-- codex-review-state:v1")
	if !present {
		return domain.ReviewerState{}, false
	}
	reviewer := domain.ReviewerState{Bot: "codex", Status: "unknown"}
	state, _, closed := strings.Cut(payload, "-->")
	var parsed struct {
		CodeReview struct {
			CommitSHA string `json:"commit_sha"`
			Status    string `json:"status"`
		} `json:"code_review"`
	}
	if closed && json.Unmarshal([]byte(state), &parsed) == nil && parsed.CodeReview.Status != "" {
		reviewer.Status = parsed.CodeReview.Status
		reviewer.HeadReviewed = parsed.CodeReview.CommitSHA
	}
	return reviewer, true
}

type reactionConnection struct {
	Nodes []struct {
		User *struct {
			TypeName string `json:"__typename"`
			Login    string `json:"login"`
		} `json:"user"`
	} `json:"nodes"`
}

// threadEntry groups thread metadata for sorted fingerprinting.
// Sorting IDs alone would mis-pair parallel slices.
type threadEntry struct {
	id       string
	resolved bool
	editedAt time.Time
}

// reviewEntry groups review metadata for sorted fingerprinting.
type reviewEntry struct {
	id          string
	state       string
	submittedAt time.Time
}

// ProbeActivity fetches lightweight review activity metadata for settlement fingerprinting.
func (c *Client) ProbeActivity(ctx context.Context, owner, repo string, pr int) (*domain.ActivitySnapshot, error) {
	ctx, cancel := withTimeout(ctx)
	defer cancel()

	vars := map[string]any{
		"owner": owner,
		"repo":  repo,
		"pr":    pr,
	}

	var resp activityResponse
	err := doWithRetry(func() error {
		return c.gql.DoWithContext(ctx, activityProbeQuery, vars, &resp)
	})
	if err != nil {
		return nil, fmt.Errorf("probe activity: %w", classifyError(err))
	}
	if resp.Repository.PullRequest == nil {
		return nil, fmt.Errorf("probe activity: pull request #%d not found", pr)
	}

	pr_ := resp.Repository.PullRequest

	// Build thread entries — keep ID and metadata together for correct sorting.
	threads := make([]threadEntry, 0, len(pr_.ReviewThreads.Nodes))
	unresolvedThreadCount := 0
	for _, t := range pr_.ReviewThreads.Nodes {
		entry := threadEntry{id: t.ID, resolved: t.IsResolved}
		if !t.IsResolved {
			unresolvedThreadCount++
		}
		if len(t.Comments.Nodes) > 0 {
			c := t.Comments.Nodes[0]
			// Prefer updatedAt (tracks edits); fall back to createdAt.
			if c.UpdatedAt != "" {
				entry.editedAt, _ = time.Parse(time.RFC3339, c.UpdatedAt)
			} else if c.CreatedAt != "" {
				entry.editedAt, _ = time.Parse(time.RFC3339, c.CreatedAt)
			}
		}
		threads = append(threads, entry)
	}

	// Sort by ID for deterministic fingerprinting — keeps parallel fields aligned.
	slices.SortFunc(threads, func(a, b threadEntry) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})

	// Build review entries — merge reviews + latestReviews, deduplicate by ID.
	seenReview := make(map[string]bool)
	reviews := make([]reviewEntry, 0, len(pr_.Reviews.Nodes)+len(pr_.LatestReviews.Nodes))

	allNodes := make([]struct {
		ID          string `json:"id"`
		State       string `json:"state"`
		SubmittedAt string `json:"submittedAt"`
	}, 0, len(pr_.Reviews.Nodes)+len(pr_.LatestReviews.Nodes))
	allNodes = append(allNodes, pr_.Reviews.Nodes...)
	allNodes = append(allNodes, pr_.LatestReviews.Nodes...)

	for _, r := range allNodes {
		if seenReview[r.ID] {
			continue
		}
		seenReview[r.ID] = true
		ts, _ := time.Parse(time.RFC3339, r.SubmittedAt)
		reviews = append(reviews, reviewEntry{id: r.ID, state: r.State, submittedAt: ts})
	}

	slices.SortFunc(reviews, func(a, b reviewEntry) int {
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})

	// Build snapshot from sorted entries.
	snap := &domain.ActivitySnapshot{
		HeadSHA:               pr_.HeadRefOid,
		ThreadCount:           pr_.ReviewThreads.TotalCount,
		UnresolvedThreadCount: unresolvedThreadCount,
		ReviewCount:           pr_.Reviews.TotalCount,
		ReviewDecision:        pr_.ReviewDecision,
	}
	if pr_.Editor != nil {
		snap.PREditorLogin = pr_.Editor.Login
		snap.PREditorType = pr_.Editor.TypeName
	}
	snap.PRReviewSignal = combinePRReviewSignals(
		classifyPRReviewSignal(pr_.Body, snap.PREditorType, snap.PREditorLogin),
		classifyPRReactionSignal(pr_.EyesReactions, pr_.ThumbsUpReactions),
	)
	codex, hasMarker, err := c.codexReviewer(ctx, vars, pr_.Comments)
	if err != nil {
		return nil, err
	}
	if hasMarker {
		snap.Reviewers = append(snap.Reviewers, codex)
		snap.PRReviewSignal = domain.PRReviewSignalReviewing
		if snap.HeadSHA != "" && codex.HeadReviewed == snap.HeadSHA && codex.Status == "completed" {
			snap.PRReviewSignal = domain.PRReviewSignalApproved
		}
	}
	for _, node := range pr_.Commits.Nodes {
		state := strings.ToLower(node.Commit.Status.Context.State)
		if node.Commit.OID != snap.HeadSHA || state == "" {
			continue
		}
		reviewer := domain.ReviewerState{Bot: "coderabbit", Status: state}
		if state == "pending" || state == "expected" {
			snap.PRReviewSignal = domain.PRReviewSignalReviewing
		} else {
			reviewer.HeadReviewed = snap.HeadSHA
		}
		snap.Reviewers = append(snap.Reviewers, reviewer)
	}
	if pr_.UpdatedAt != "" {
		snap.PRUpdatedAt, _ = time.Parse(time.RFC3339, pr_.UpdatedAt)
	}
	if pr_.LastEditedAt != nil && *pr_.LastEditedAt != "" {
		snap.PRLastEditedAt, _ = time.Parse(time.RFC3339, *pr_.LastEditedAt)
	}
	for _, r := range pr_.ReactionGroups {
		snap.ReactionCounts = append(snap.ReactionCounts, domain.ReactionStat{
			Content:    r.Content,
			TotalCount: r.Reactors.TotalCount,
		})
	}
	for _, t := range threads {
		snap.ThreadIDs = append(snap.ThreadIDs, t.id)
		snap.ThreadStates = append(snap.ThreadStates, t.resolved)
		snap.ThreadEdits = append(snap.ThreadEdits, t.editedAt)
	}
	for _, r := range reviews {
		snap.ReviewIDs = append(snap.ReviewIDs, r.id)
		snap.ReviewStates = append(snap.ReviewStates, r.state)
		snap.ReviewTimes = append(snap.ReviewTimes, r.submittedAt)
	}

	return snap, nil
}

// CanFastSettleReview reports whether a PR-level signal says the bot review is done.
// The final status fetch still decides merge readiness; this only shortens the await phase.
func CanFastSettleReview(snap *domain.ActivitySnapshot) bool {
	if snap == nil {
		return false
	}
	if snap.PRReviewSignal != domain.PRReviewSignalApproved {
		return false
	}
	if snap.ThreadCount != len(snap.ThreadIDs) {
		return false
	}
	if snap.UnresolvedThreadCount > 0 {
		return false
	}
	if snap.ReviewDecision == string(domain.ReviewChangesRequested) {
		return false
	}
	return true
}

// HasExistingReviewState lets a quiet window start on a PR that
// already has review evidence when the monitor begins.
func HasExistingReviewState(snap *domain.ActivitySnapshot) bool {
	if snap.ThreadCount > 0 {
		return true
	}
	return slices.ContainsFunc(snap.Reviewers, func(reviewer domain.ReviewerState) bool {
		// The probe only populates HeadReviewed for terminal CodeRabbit statuses.
		return snap.HeadSHA != "" && reviewer.HeadReviewed == snap.HeadSHA && reviewer.Bot == "coderabbit"
	})
}

func classifyPRReviewSignal(body, editorType, editorLogin string) domain.PRReviewSignal {
	if !isCodexBotEditor(editorType, editorLogin) {
		return domain.PRReviewSignalNone
	}
	foundReviewing := false
	foundApproved := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "-*#> \t")
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if hasThumbsUpToken(line, lower) && isCompactReviewMarkerLine(line, lower, stripThumbsUpTokens) {
			foundApproved = true
		}
		if hasEyesToken(line, lower) && isCompactReviewMarkerLine(line, lower, stripEyesTokens) {
			foundReviewing = true
		}
	}
	if foundReviewing {
		return domain.PRReviewSignalReviewing
	}
	if foundApproved {
		return domain.PRReviewSignalApproved
	}
	return domain.PRReviewSignalNone
}

func classifyPRReactionSignal(eyes, thumbsUp reactionConnection) domain.PRReviewSignal {
	if hasCodexReaction(eyes) {
		return domain.PRReviewSignalReviewing
	}
	if hasCodexReaction(thumbsUp) {
		return domain.PRReviewSignalApproved
	}
	return domain.PRReviewSignalNone
}

func combinePRReviewSignals(signals ...domain.PRReviewSignal) domain.PRReviewSignal {
	foundApproved := false
	for _, signal := range signals {
		switch signal {
		case domain.PRReviewSignalReviewing:
			return domain.PRReviewSignalReviewing
		case domain.PRReviewSignalApproved:
			foundApproved = true
		}
	}
	if foundApproved {
		return domain.PRReviewSignalApproved
	}
	return domain.PRReviewSignalNone
}

func hasCodexReaction(reactions reactionConnection) bool {
	for _, reaction := range reactions.Nodes {
		if reaction.User == nil {
			continue
		}
		if isCodexBotEditor(reaction.User.TypeName, reaction.User.Login) {
			return true
		}
	}
	return false
}

func isCodexBotEditor(typeName, login string) bool {
	normalizedLogin := strings.TrimSuffix(strings.ToLower(login), "[bot]")
	if normalizedLogin == "chatgpt-codex-connector" {
		return true
	}
	return typeName == "Bot" && strings.Contains(normalizedLogin, "codex")
}

func hasEyesToken(line, lower string) bool {
	return strings.Contains(line, "👀") || strings.Contains(lower, ":eyes:")
}

func hasThumbsUpToken(line, lower string) bool {
	return strings.Contains(line, "👍") ||
		strings.Contains(lower, ":+1:") ||
		strings.Contains(lower, ":thumbsup:") ||
		strings.Contains(lower, ":thumbs_up:") ||
		strings.Contains(lower, "thumbs up")
}

func isCompactReviewMarkerLine(line, lower string, stripToken func(string) string) bool {
	if len([]rune(line)) > 64 {
		return false
	}
	remaining := stripToken(lower)
	for _, token := range []string{
		"codex", "openai", "review", "reviewer", "status", "bot",
		"complete", "completed", "done", "approved", "running",
		"started", "starting", "in progress", "reviewing",
	} {
		remaining = strings.ReplaceAll(remaining, token, "")
	}
	remaining = strings.Trim(remaining, " \t:-_[](){}|/\\.,;")
	return remaining == ""
}

func stripEyesTokens(lower string) string {
	lower = strings.ReplaceAll(lower, "👀", "")
	lower = strings.ReplaceAll(lower, ":eyes:", "")
	return lower
}

func stripThumbsUpTokens(lower string) string {
	for _, token := range []string{"👍", ":+1:", ":thumbsup:", ":thumbs_up:", "thumbs up"} {
		lower = strings.ReplaceAll(lower, token, "")
	}
	return lower
}

// Fingerprint computes a SHA-256 hash of the activity snapshot for change detection.
// Any structural change — new thread, edited thread, resolved thread, new review,
// review state change, or new push — produces a different hash.
func Fingerprint(snap *domain.ActivitySnapshot) string {
	h := sha256.New()
	fmt.Fprintf(h, "head:%s\n", snap.HeadSHA)
	fmt.Fprintf(h, "pr:%d:%d:%s:%s:%s\n",
		snap.PRUpdatedAt.UnixNano(),
		snap.PRLastEditedAt.UnixNano(),
		snap.PREditorType+"/"+snap.PREditorLogin,
		snap.PRReviewSignal,
		snap.ReviewDecision)
	fmt.Fprintf(h, "tc:%d utc:%d rc:%d\n", snap.ThreadCount, snap.UnresolvedThreadCount, snap.ReviewCount)
	for _, reviewer := range snap.Reviewers {
		fmt.Fprintf(h, "bot:%s:%s:%s\n", reviewer.Bot, reviewer.HeadReviewed, reviewer.Status)
	}
	for _, r := range snap.ReactionCounts {
		fmt.Fprintf(h, "reaction:%s:%d\n", r.Content, r.TotalCount)
	}
	for i, id := range snap.ThreadIDs {
		resolved := false
		if i < len(snap.ThreadStates) {
			resolved = snap.ThreadStates[i]
		}
		var edited time.Time
		if i < len(snap.ThreadEdits) {
			edited = snap.ThreadEdits[i]
		}
		fmt.Fprintf(h, "t:%s:%v:%d\n", id, resolved, edited.UnixNano())
	}
	for i, id := range snap.ReviewIDs {
		state := ""
		if i < len(snap.ReviewStates) {
			state = snap.ReviewStates[i]
		}
		var submitted time.Time
		if i < len(snap.ReviewTimes) {
			submitted = snap.ReviewTimes[i]
		}
		fmt.Fprintf(h, "r:%s:%s:%d\n", id, state, submitted.UnixNano())
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
