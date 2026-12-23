package domain

import "time"

// ReviewThread represents a PR review thread from GitHub.
type ReviewThread struct {
	ID                 string    `json:"id"`
	Path               string    `json:"path"`
	Line               int       `json:"line"`
	StartLine          int       `json:"start_line,omitempty"`
	DiffSide           string    `json:"diff_side,omitempty"`
	IsResolved         bool      `json:"is_resolved"`
	IsOutdated         bool      `json:"is_outdated"`
	ViewerCanResolve   bool      `json:"viewer_can_resolve"`
	ViewerCanUnresolve bool      `json:"viewer_can_unresolve"`
	ViewerCanReply     bool      `json:"viewer_can_reply"`
	Comments           []Comment `json:"comments"`
}

// Comment represents a single comment within a review thread.
type Comment struct {
	ID         string    `json:"id"`
	DatabaseID int64     `json:"database_id"`
	IsPending  bool      `json:"is_pending,omitempty"` // in the viewer's unsubmitted review, so only the viewer sees it
	Author     string    `json:"author"`
	IsBot      bool      `json:"is_bot"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
	URL        string    `json:"url"`
	DiffHunk   string    `json:"diff_hunk,omitempty"`
	Path       string    `json:"path,omitempty"`
}

// IsBotOriginated reports whether the thread was started by a bot.
func (t ReviewThread) IsBotOriginated() bool {
	return len(t.Comments) > 0 && t.Comments[0].IsBot
}

// IsUnanswered reports whether the thread has no published replies (only the
// initial comment).
func (t ReviewThread) IsUnanswered() bool {
	published := 0
	for _, c := range t.Comments {
		if !c.IsPending {
			published++
		}
	}
	return published <= 1
}

// CommentsResult wraps the result of fetching review threads.
type CommentsResult struct {
	PRNumber        int            `json:"pr_number"`
	Threads         []ReviewThread `json:"threads"`
	TotalCount      int            `json:"total_count"`
	ResolvedCount   int            `json:"resolved_count"`
	UnresolvedCount int            `json:"unresolved_count"`
	BotThreadCount  int            `json:"bot_thread_count"`
	UnansweredCount int            `json:"unanswered_count"`
	Since           string         `json:"since,omitempty"`
}

// CommentGroup represents a group of threads under a common key.
type CommentGroup struct {
	Key     string         `json:"key"`
	Threads []ReviewThread `json:"threads"`
}

// GroupedCommentsResult wraps grouped comment output.
type GroupedCommentsResult struct {
	PRNumber        int            `json:"pr_number"`
	GroupBy         string         `json:"group_by"`
	Groups          []CommentGroup `json:"groups"`
	TotalCount      int            `json:"total_count"`
	ResolvedCount   int            `json:"resolved_count"`
	UnresolvedCount int            `json:"unresolved_count"`
}

// OverallStatus represents the aggregate CI status.
type OverallStatus string

const (
	StatusPass    OverallStatus = "pass"
	StatusFail    OverallStatus = "failure"
	StatusPending OverallStatus = "pending"
)

// IsFailConclusion returns true if a check run conclusion is classified as a failure.
// This includes: failure, timed_out, action_required, startup_failure, stale, cancelled.
// Matches the classification in github.classifyCheckStatus.
func IsFailConclusion(conclusion string) bool {
	switch conclusion {
	case "failure", "timed_out", "action_required", "startup_failure", "stale", "cancelled":
		return true
	default:
		return false
	}
}

// AggregateStatus returns the highest-priority status: fail > pending > pass.
func AggregateStatus(statuses []OverallStatus) OverallStatus {
	result := StatusPass
	for _, s := range statuses {
		switch s {
		case StatusFail:
			return StatusFail
		case StatusPending:
			result = StatusPending
		}
	}
	return result
}

// CheckRun represents a CI check run.
type CheckRun struct {
	ID             int64        `json:"id"`
	Name           string       `json:"name"`
	Status         string       `json:"status"`     // queued, in_progress, completed
	Conclusion     string       `json:"conclusion"` // success, failure, neutral, cancelled, skipped, timed_out, action_required
	StartedAt      time.Time    `json:"started_at"`
	CompletedAt    time.Time    `json:"completed_at,omitzero"`
	HTMLURL        string       `json:"html_url"`
	Annotations    []Annotation `json:"annotations,omitempty"`
	LogExcerpt     string       `json:"log_excerpt,omitempty"`
	IsCommitStatus bool         `json:"-"`
}

// Annotation represents a check run annotation (lint error, test failure, etc.).
type Annotation struct {
	Path            string `json:"path"`
	StartLine       int    `json:"start_line"`
	EndLine         int    `json:"end_line"`
	AnnotationLevel string `json:"annotation_level"` // notice, warning, failure
	Title           string `json:"title"`
	Message         string `json:"message"`
}

// ChecksResult wraps the result of fetching check runs.
type ChecksResult struct {
	PRNumber      int           `json:"pr_number"`
	HeadSHA       string        `json:"head_sha"`
	OverallStatus OverallStatus `json:"overall_status"`
	Checks        []CheckRun    `json:"checks"`
	PassCount     int           `json:"pass_count"`
	FailCount     int           `json:"fail_count"`
	PendingCount  int           `json:"pending_count"`
	Since         string        `json:"since,omitempty"`
	// Fallback says why checks were rebuilt from Actions jobs and commit
	// statuses instead of check runs. Empty when check runs were readable.
	Fallback string `json:"fallback,omitempty"`
}

// ReviewState represents the state of a PR review.
type ReviewState string

const (
	ReviewApproved         ReviewState = "APPROVED"
	ReviewChangesRequested ReviewState = "CHANGES_REQUESTED"
	ReviewCommented        ReviewState = "COMMENTED"
	ReviewPending          ReviewState = "PENDING"
	ReviewDismissed        ReviewState = "DISMISSED"
)

// Review represents a pull request review.
type Review struct {
	ID          string      `json:"id"`
	DatabaseID  int64       `json:"database_id,omitempty"`
	Author      string      `json:"author"`
	AuthorType  string      `json:"author_type,omitempty"`
	IsBot       bool        `json:"is_bot,omitempty"`
	State       ReviewState `json:"state"`
	CommitID    string      `json:"commit_id,omitempty"`
	IsStale     bool        `json:"is_stale,omitempty"`
	Body        string      `json:"body,omitempty"`
	SubmittedAt time.Time   `json:"submitted_at"`
}

// ReplyResult represents the result of posting a reply to a thread.
type ReplyResult struct {
	ThreadID     string         `json:"thread_id"`
	CommentID    int64          `json:"comment_id"`
	URL          string         `json:"url"`
	Body         string         `json:"body"`
	CreatedAt    time.Time      `json:"created_at"`
	Resolved     *ResolveResult `json:"resolved,omitempty"`
	ResolveError string         `json:"resolve_error,omitempty"`
}

// ResolveResult represents the result of resolving/unresolving a single thread.
type ResolveResult struct {
	ThreadID   string `json:"thread_id"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	IsResolved bool   `json:"is_resolved"`
	Action     string `json:"action"` // "resolved" or "unresolved"
}

// ResolveError records a per-thread resolution failure.
type ResolveError struct {
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
}

// ResolveResults wraps results from one or more resolve/unresolve operations.
type ResolveResults struct {
	Results      []ResolveResult `json:"results"`
	SuccessCount int             `json:"success_count"`
	FailureCount int             `json:"failure_count"`
	SkippedCount int             `json:"skipped_count,omitempty"`
	Errors       []ResolveError  `json:"errors,omitempty"`
	DryRun       bool            `json:"dry_run,omitempty"`
}

// DismissResult represents the result of dismissing a single stale review.
type DismissResult struct {
	ReviewID    string      `json:"review_id"`
	DatabaseID  int64       `json:"database_id,omitempty"`
	Author      string      `json:"author"`
	IsBot       bool        `json:"is_bot,omitempty"`
	State       ReviewState `json:"state"`
	CommitID    string      `json:"commit_id,omitempty"`
	IsStale     bool        `json:"is_stale"`
	Dismissed   bool        `json:"dismissed"`
	Action      string      `json:"action"` // "dismissed" or "would_dismiss"
	Message     string      `json:"message,omitempty"`
	SubmittedAt time.Time   `json:"submitted_at,omitempty"`
}

// DismissError records a per-review dismissal failure.
type DismissError struct {
	ReviewID string `json:"review_id"`
	Message  string `json:"message"`
}

// DismissResults wraps results from one or more dismiss operations.
type DismissResults struct {
	Results      []DismissResult `json:"results"`
	SuccessCount int             `json:"success_count"`
	FailureCount int             `json:"failure_count"`
	Errors       []DismissError  `json:"errors,omitempty"`
	DryRun       bool            `json:"dry_run,omitempty"`
}

// ReviewWatchPhase represents the current phase of the review-await watch mode.
type ReviewWatchPhase string

const (
	ReviewPhaseNone    ReviewWatchPhase = ""
	ReviewPhaseWaiting ReviewWatchPhase = "awaiting"
	ReviewPhaseSettled ReviewWatchPhase = "settled"
	ReviewPhaseTimeout ReviewWatchPhase = "timeout"
)

type ReviewConfidence string

const (
	ReviewConfidenceNone   ReviewConfidence = ""
	ReviewConfidenceLow    ReviewConfidence = "low"
	ReviewConfidenceMedium ReviewConfidence = "medium"
	ReviewConfidenceHigh   ReviewConfidence = "high"
)

type PRReviewSignal string

const (
	PRReviewSignalNone      PRReviewSignal = ""
	PRReviewSignalReviewing PRReviewSignal = "reviewing"
	PRReviewSignalApproved  PRReviewSignal = "approved"
)

// ReviewMonitor carries the result of the review-await phase.
// Durations stored as integer seconds; formatters handle human-readable display.
type ReviewMonitor struct {
	Phase         ReviewWatchPhase `json:"phase"`
	Confidence    ReviewConfidence `json:"confidence,omitempty"`
	ActivityCount int              `json:"activity_count"`
	WaitSeconds   int              `json:"wait_seconds"`
	TailProbes    int              `json:"tail_probes,omitempty"`
	TailRearmed   bool             `json:"tail_rearmed,omitempty"`
	Reviewers     []ReviewerState  `json:"reviewers"`
}

type ReviewerState struct {
	Bot          string `json:"bot"`
	HeadReviewed string `json:"head_reviewed"`
	Status       string `json:"status"`
}

// ReviewSettlement is kept as a compatibility alias for older code and output.
type ReviewSettlement = ReviewMonitor

// NewReviewMonitor constructs a monitor payload with consistent confidence semantics.
func NewReviewMonitor(
	phase ReviewWatchPhase,
	activityCount int,
	waitSeconds int,
	tailProbes int,
	tailRearmed bool,
) ReviewMonitor {
	return ReviewMonitor{
		Phase:         phase,
		Confidence:    reviewConfidenceFor(phase, activityCount, tailProbes),
		ActivityCount: activityCount,
		WaitSeconds:   waitSeconds,
		TailProbes:    tailProbes,
		TailRearmed:   tailRearmed,
		Reviewers:     []ReviewerState{},
	}
}

func reviewConfidenceFor(
	phase ReviewWatchPhase,
	activityCount int,
	tailProbes int,
) ReviewConfidence {
	switch phase {
	case ReviewPhaseSettled:
		if activityCount > 0 {
			if tailProbes > 0 {
				return ReviewConfidenceHigh
			}
			return ReviewConfidenceMedium
		}
		if tailProbes > 0 {
			return ReviewConfidenceMedium
		}
	case ReviewPhaseTimeout:
		return ReviewConfidenceLow
	}
	return ReviewConfidenceNone
}

// ActivitySnapshot captures lightweight review activity metadata for settlement fingerprinting.
// A single GraphQL query populates this; changes in any field produce a different fingerprint hash.
type ActivitySnapshot struct {
	HeadSHA               string          `json:"head_sha"`
	PRUpdatedAt           time.Time       `json:"pr_updated_at,omitempty"`
	PRLastEditedAt        time.Time       `json:"pr_last_edited_at,omitempty"`
	PREditorLogin         string          `json:"pr_editor_login,omitempty"`
	PREditorType          string          `json:"pr_editor_type,omitempty"`
	PRReviewSignal        PRReviewSignal  `json:"pr_review_signal,omitempty"`
	ReviewDecision        string          `json:"review_decision,omitempty"`
	ThreadCount           int             `json:"thread_count"`
	UnresolvedThreadCount int             `json:"unresolved_thread_count,omitempty"`
	ReviewCount           int             `json:"review_count"`
	ThreadIDs             []string        `json:"thread_ids"`
	ThreadStates          []bool          `json:"thread_states"` // isResolved per thread
	ThreadEdits           []time.Time     `json:"thread_edits"`  // updatedAt per thread
	ReviewIDs             []string        `json:"review_ids"`
	ReviewStates          []string        `json:"review_states"` // state per review
	ReviewTimes           []time.Time     `json:"review_times"`  // submittedAt per review
	ReactionCounts        []ReactionStat  `json:"reaction_counts,omitempty"`
	Reviewers             []ReviewerState `json:"reviewers,omitempty"`
}

type ReactionStat struct {
	Content    string `json:"content"`
	TotalCount int    `json:"total_count"`
}

// WatchEvent represents a single check status change during watch mode.
type WatchEvent struct {
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Timestamp  time.Time `json:"timestamp"`
}

// WatchStatus represents the aggregate status emitted on each poll cycle.
type WatchStatus struct {
	Timestamp      time.Time     `json:"timestamp"`
	OverallStatus  OverallStatus `json:"overall_status"`
	Completed      int           `json:"completed"`
	Total          int           `json:"total"`
	PassCount      int           `json:"pass_count"`
	FailCount      int           `json:"fail_count"`
	PendingCount   int           `json:"pending_count"`
	Events         []WatchEvent  `json:"events,omitempty"`
	Final          bool          `json:"final"`
	Fallback       string        `json:"fallback,omitempty"` // see ChecksResult.Fallback
	RestartHeadSHA string        `json:"restart_head_sha,omitempty"`

	// Review-await phase fields (populated only during --await-review).
	ReviewPhase      ReviewWatchPhase `json:"review_phase,omitempty"`
	ReviewConfidence ReviewConfidence `json:"review_confidence,omitempty"`
	ReviewIdleSecs   int              `json:"review_idle_secs,omitempty"`
	ReviewTimeoutIn  int              `json:"review_timeout_in,omitempty"`
	ReviewTailProbes int              `json:"review_tail_probes,omitempty"`
}

// StatusResult combines all PR data for the status command.
type StatusResult struct {
	PRNumber      int               `json:"pr_number"`
	Comments      CommentsResult    `json:"comments"`
	Checks        ChecksResult      `json:"checks"`
	Reviews       []Review          `json:"reviews"`
	StaleReviews  []Review          `json:"stale_reviews"`
	IsMergeReady  bool              `json:"is_merge_ready"`
	MergeState    string            `json:"merge_state"`
	Blockers      []string          `json:"blockers"`
	PRAge         string            `json:"pr_age,omitempty"`
	LastUpdate    string            `json:"last_update,omitempty"`
	ReviewCycles  int               `json:"review_cycles,omitempty"`
	ReviewMonitor *ReviewMonitor    `json:"review_monitor,omitempty"`
	ReviewSettled *ReviewSettlement `json:"review_settled,omitempty"`
}
