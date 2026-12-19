// Package tui implements the ghent interactive Bubble Tea TUI.
//
// The root App model manages view state, routes key events to the active view,
// handles Tab switching between top-level views, and renders the shared
// status bar + help bar framing all views.
package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/indrasvat/gh-ghent/internal/domain"
	"github.com/indrasvat/gh-ghent/internal/tui/components"
	"github.com/indrasvat/gh-ghent/internal/tui/styles"
)

// View represents the active TUI view.
type View int

const (
	ViewCommentsList   View = iota // Top-level comments list
	ViewCommentsExpand             // Expanded single thread
	ViewChecksList                 // Top-level checks list
	ViewChecksLog                  // Expanded single check log
	ViewResolve                    // Multi-select resolve
	ViewStatus                     // Status dashboard
	ViewWatch                      // Watch mode (spinner + progress)
)

// String returns a human-readable name for the view.
func (v View) String() string {
	switch v {
	case ViewCommentsList:
		return "comments"
	case ViewCommentsExpand:
		return "comments-expand"
	case ViewChecksList:
		return "checks"
	case ViewChecksLog:
		return "checks-log"
	case ViewResolve:
		return "resolve"
	case ViewStatus:
		return "status"
	case ViewWatch:
		return "watch"
	default:
		return "unknown"
	}
}

// isDetail returns true for drill-in views (Esc returns to parent).
func (v View) isDetail() bool {
	return v == ViewCommentsExpand || v == ViewChecksLog
}

// parentView returns the list view a detail view should return to.
func (v View) parentView() View {
	switch v {
	case ViewCommentsExpand:
		return ViewCommentsList
	case ViewChecksLog:
		return ViewChecksList
	default:
		return v
	}
}

// ── Async data loading messages ──────────────────────────────────

// commentsLoadedMsg is sent when the comments fetch completes.
type commentsLoadedMsg struct {
	result *domain.CommentsResult
	err    error
}

// checksLoadedMsg is sent when the checks fetch completes.
type checksLoadedMsg struct {
	result *domain.ChecksResult
	err    error
}

// reviewsLoadedMsg is sent when the reviews fetch completes.
type reviewsLoadedMsg struct {
	reviews   []domain.Review
	mergeInfo domain.MergeInfo
	err       error
}

// FetchCommentsFunc fetches review threads for a PR.
type FetchCommentsFunc func() (*domain.CommentsResult, error)

// FetchChecksFunc fetches check runs for a PR.
type FetchChecksFunc func() (*domain.ChecksResult, error)

// FetchReviewsFunc fetches reviews for a PR.
type FetchReviewsFunc func() ([]domain.Review, domain.MergeInfo, error)

// App is the root Bubble Tea model for the ghent TUI.
type App struct {
	// View state
	activeView View
	prevView   View // for Esc to return from status/resolve

	// Terminal dimensions — propagated to ALL sub-models on WindowSizeMsg.
	width  int
	height int

	// Shared data
	repo     string // "owner/repo"
	pr       int
	comments *domain.CommentsResult
	checks   *domain.ChecksResult
	reviews  []domain.Review

	// Loading state for async data fetching.
	commentsLoading bool
	checksLoading   bool
	reviewsLoading  bool
	loadErrors      []string

	// Async fetch functions (set by CLI, fired in Init).
	fetchCommentsFn FetchCommentsFunc
	fetchChecksFn   FetchChecksFunc
	fetchReviewsFn  FetchReviewsFunc

	// Resolver callback for resolve view mutations.
	resolveFunc func(threadID string) error

	// Key map
	keys AppKeyMap

	// Sub-models
	commentsList     commentsListModel
	commentsExpanded commentsExpandedModel
	checksList       checksListModel
	checksLog        checksLogModel
	resolve          resolveModel
	status           statusModel
	watcher          watcherModel
}

// NewApp creates a new App model with the given repo, PR, and initial view.
func NewApp(repo string, pr int, initialView View) App {
	return App{
		activeView: initialView,
		prevView:   initialView, // Esc is no-op until user navigates away
		repo:       repo,
		pr:         pr,
		keys:       DefaultKeyMap(),
	}
}

// Init implements tea.Model.
func (a App) Init() tea.Cmd {
	if a.activeView == ViewWatch {
		return a.watcher.Init()
	}

	// Fire async data fetches if configured.
	var cmds []tea.Cmd
	if a.fetchCommentsFn != nil {
		fn := a.fetchCommentsFn
		cmds = append(cmds, func() tea.Msg {
			result, err := fn()
			return commentsLoadedMsg{result: result, err: err}
		})
	}
	if a.fetchChecksFn != nil {
		fn := a.fetchChecksFn
		cmds = append(cmds, func() tea.Msg {
			result, err := fn()
			return checksLoadedMsg{result: result, err: err}
		})
	}
	if a.fetchReviewsFn != nil {
		fn := a.fetchReviewsFn
		cmds = append(cmds, func() tea.Msg {
			reviews, mergeInfo, err := fn()
			return reviewsLoadedMsg{reviews: reviews, mergeInfo: mergeInfo, err: err}
		})
	}
	if len(cmds) > 0 {
		return tea.Batch(cmds...)
	}
	return nil
}

// Update implements tea.Model.
//
// CRITICAL: Uses `typedMsg := msg.(type)` pattern to avoid switch shadowing
// (pitfall #5 in testing-strategy.md).
func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// CRITICAL: Declare typedMsg outside the switch to avoid shadowing (pitfall #5).
	switch typedMsg := msg.(type) {
	case tea.WindowSizeMsg:
		// CRITICAL: Propagate to ALL sub-models, active AND inactive (pitfall #7).
		a.width = typedMsg.Width
		a.height = typedMsg.Height
		contentHeight := max(a.height-2, 1) // minus status bar + help bar
		a.commentsList.setSize(a.width, contentHeight)
		a.commentsExpanded.setSize(a.width, contentHeight)
		a.checksList.setSize(a.width, contentHeight)
		a.checksLog.setSize(a.width, contentHeight)
		a.resolve.setSize(a.width, contentHeight)
		a.status.setSize(a.width, contentHeight)
		a.watcher.setSize(a.width, contentHeight)
		return a, nil

	case tea.KeyMsg:
		return a.handleKey(typedMsg)

	// Async data loaded messages — progressive rendering.
	case commentsLoadedMsg:
		a.commentsLoading = false
		a.status.loading = a.isLoading()
		if typedMsg.err != nil {
			a.loadErrors = append(a.loadErrors, fmt.Sprintf("threads: %v", typedMsg.err))
			a.status.hasErrors = true
		} else {
			a.SetComments(typedMsg.result)
			contentHeight := max(a.height-2, 1)
			a.commentsList.setSize(a.width, contentHeight)
			a.resolve.setSize(a.width, contentHeight)
		}
		a.status.recomputeMaxScroll()
		return a, nil

	case checksLoadedMsg:
		a.checksLoading = false
		a.status.loading = a.isLoading()
		if typedMsg.err != nil {
			a.loadErrors = append(a.loadErrors, fmt.Sprintf("checks: %v", typedMsg.err))
			a.status.hasErrors = true
		} else {
			a.SetChecks(typedMsg.result)
			if typedMsg.result != nil {
				a.status.checkReviewHead(typedMsg.result.HeadSHA)
			}
			contentHeight := max(a.height-2, 1)
			a.checksList.setSize(a.width, contentHeight)
		}
		a.status.recomputeMaxScroll()
		return a, nil

	case reviewsLoadedMsg:
		a.reviewsLoading = false
		a.status.loading = a.isLoading()
		if typedMsg.err != nil {
			a.loadErrors = append(a.loadErrors, fmt.Sprintf("reviews: %v", typedMsg.err))
			a.status.hasErrors = true
		} else {
			a.SetReviews(typedMsg.reviews)
			a.status.mergeInfo = typedMsg.mergeInfo
			a.status.checkReviewHead(typedMsg.mergeInfo.HeadSHA)
		}
		a.status.recomputeMaxScroll()
		return a, nil

	// Messages from sub-models
	case selectThreadMsg:
		a.activeView = ViewCommentsExpand
		if a.comments != nil {
			a.commentsExpanded = newCommentsExpandedModel(a.comments.Threads, typedMsg.threadIdx)
			contentHeight := max(a.height-2, 1)
			a.commentsExpanded.setSize(a.width, contentHeight)
		}
		return a, nil

	case resolveRequestMsg:
		// Execute resolve mutations via the resolver callback.
		if a.resolveFunc != nil {
			var cmds []tea.Cmd
			for _, id := range typedMsg.threadIDs {
				threadID := id // capture
				cmds = append(cmds, func() tea.Msg {
					err := a.resolveFunc(threadID)
					return resolveThreadMsg{threadID: threadID, err: err}
				})
			}
			return a, tea.Batch(cmds...)
		}
		return a, nil

	case selectCheckMsg:
		a.activeView = ViewChecksLog
		if a.checks != nil && typedMsg.checkIdx >= 0 && typedMsg.checkIdx < len(a.checks.Checks) {
			a.checksLog = newChecksLogModel(&a.checks.Checks[typedMsg.checkIdx])
			contentHeight := max(a.height-2, 1)
			a.checksLog.setSize(a.width, contentHeight)
		}
		return a, nil

	case clipboardCopyMsg:
		// Clipboard operation completed — consumed silently.
		return a, nil

	case rerunResultMsg:
		// Re-run operation completed — consumed silently.
		return a, nil

	case watchDoneMsg:
		// Watch phase complete — transition to status view with fresh data.
		a.activeView = ViewStatus
		a.status.loading = true
		a.status.reviewMonitor = typedMsg.settlement
		a.status.reviewHeadSHA = typedMsg.headSHA
		a.status.reviewHeadChanged = false
		a.status.recomputeMaxScroll()

		// Fire async fetches for the final status data.
		var cmds []tea.Cmd
		if a.fetchCommentsFn != nil {
			fn := a.fetchCommentsFn
			a.commentsLoading = true
			cmds = append(cmds, func() tea.Msg {
				result, err := fn()
				return commentsLoadedMsg{result: result, err: err}
			})
		}
		if a.fetchChecksFn != nil {
			fn := a.fetchChecksFn
			a.checksLoading = true
			cmds = append(cmds, func() tea.Msg {
				result, err := fn()
				return checksLoadedMsg{result: result, err: err}
			})
		}
		if a.fetchReviewsFn != nil {
			fn := a.fetchReviewsFn
			a.reviewsLoading = true
			cmds = append(cmds, func() tea.Msg {
				reviews, mergeInfo, err := fn()
				return reviewsLoadedMsg{reviews: reviews, mergeInfo: mergeInfo, err: err}
			})
		}
		a.status.loading = a.isLoading()
		if len(cmds) > 0 {
			return a, tea.Batch(cmds...)
		}
		return a, nil
	}

	// Forward other messages to the active view's sub-model.
	return a.forwardToActiveView(msg)
}

// handleKey processes key events with routing based on active view.
func (a App) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Quit from any view.
	if key.Matches(msg, a.keys.Quit) {
		return a, tea.Quit
	}

	// Tab/Shift+Tab: cycle top-level views (comments ↔ checks).
	if key.Matches(msg, a.keys.Tab) {
		a = a.cycleView(1)
		return a, nil
	}
	if key.Matches(msg, a.keys.ShiftTab) {
		a = a.cycleView(-1)
		return a, nil
	}

	// Esc: back to parent list from detail views.
	if key.Matches(msg, a.keys.Esc) {
		if a.activeView.isDetail() {
			a.activeView = a.activeView.parentView()
			return a, nil
		}
		// In resolve confirming state, forward Esc to cancel the confirmation dialog.
		if a.activeView == ViewResolve && a.resolve.state == resolveStateConfirming {
			return a.forwardToActiveView(tea.Msg(msg))
		}
		// Return to previous view if set (covers status→comments, status→checks, etc.).
		if a.prevView != a.activeView {
			a.activeView = a.prevView
			return a, nil
		}
		return a, nil
	}

	// Comments list: 'r' switches to resolve view.
	if a.activeView == ViewCommentsList {
		if key.Matches(msg, a.keys.Resolve) {
			a.prevView = ViewCommentsList
			a.activeView = ViewResolve
			return a, nil
		}
	}

	// Comments expanded: 'r' resolves the current thread directly.
	if a.activeView == ViewCommentsExpand {
		if key.Matches(msg, a.keys.Resolve) {
			if a.resolveFunc != nil &&
				a.commentsExpanded.threadIdx >= 0 &&
				a.commentsExpanded.threadIdx < len(a.commentsExpanded.threads) {
				t := a.commentsExpanded.threads[a.commentsExpanded.threadIdx]
				if t.ViewerCanResolve {
					resolveFunc := a.resolveFunc
					threadID := t.ID
					return a, func() tea.Msg {
						err := resolveFunc(threadID)
						return resolveThreadMsg{threadID: threadID, err: err}
					}
				}
			}
			return a, nil
		}
	}

	// Checks list: 'R' re-runs failed checks.
	if a.activeView == ViewChecksList {
		if key.Matches(msg, a.keys.Rerun) {
			if a.checks != nil && a.checks.FailCount > 0 {
				return a, rerunFailedChecks(a.repo, a.checks.Checks)
			}
			return a, nil
		}
	}

	// Status-specific shortcuts: c/k/r jump to views, o/R actions, j/↑/↓ scroll.
	if a.activeView == ViewStatus {
		switch {
		case key.Matches(msg, a.keys.Comments):
			a.prevView = ViewStatus
			a.activeView = ViewCommentsList
			return a, nil
		case key.Matches(msg, a.keys.Checks):
			a.prevView = ViewStatus
			a.activeView = ViewChecksList
			return a, nil
		case key.Matches(msg, a.keys.Resolve):
			a.prevView = ViewStatus
			a.activeView = ViewResolve
			return a, nil
		case key.Matches(msg, a.keys.OpenPR):
			if a.repo != "" && a.pr > 0 {
				url := fmt.Sprintf("https://github.com/%s/pull/%d", a.repo, a.pr)
				return a, openInBrowser(url)
			}
			return a, nil
		case key.Matches(msg, a.keys.Rerun):
			if a.checks != nil && a.checks.FailCount > 0 {
				return a, rerunFailedChecks(a.repo, a.checks.Checks)
			}
			return a, nil
		}
		// Scroll: j/↓ = down, ↑ = up (k is taken by checks shortcut).
		switch msg.String() {
		case "j", "down":
			a.status.scrollDown()
			return a, nil
		case "up":
			a.status.scrollUp()
			return a, nil
		}
	}

	// Forward remaining keys to the active sub-model.
	return a.forwardToActiveView(tea.Msg(msg))
}

// forwardToActiveView dispatches a message to the active sub-model.
func (a App) forwardToActiveView(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch a.activeView {
	case ViewCommentsList:
		a.commentsList, cmd = a.commentsList.Update(msg)
	case ViewCommentsExpand:
		a.commentsExpanded, cmd = a.commentsExpanded.Update(msg)
	case ViewChecksList:
		a.checksList, cmd = a.checksList.Update(msg)
	case ViewChecksLog:
		a.checksLog, cmd = a.checksLog.Update(msg)
	case ViewResolve:
		a.resolve, cmd = a.resolve.Update(msg)
	case ViewWatch:
		a.watcher, cmd = a.watcher.Update(msg)
	}
	return a, cmd
}

// cycleView switches between top-level views (comments ↔ checks).
func (a App) cycleView(direction int) App {
	topLevelViews := []View{ViewCommentsList, ViewChecksList}
	current := 0
	for i, v := range topLevelViews {
		if a.activeView == v || a.activeView.parentView() == v {
			current = i
			break
		}
	}
	next := (current + direction + len(topLevelViews)) % len(topLevelViews)
	a.activeView = topLevelViews[next]
	return a
}

// View implements tea.Model.
// Renders: status bar (top) + active view (middle) + help bar (bottom).
func (a App) View() string {
	if a.width == 0 || a.height == 0 {
		return ""
	}

	// Status bar (top)
	statusBar := a.renderStatusBar()

	// Help bar (bottom)
	helpBar := a.renderHelpBar()

	// Content area: total height minus status bar (1 line) and help bar (1 line)
	contentHeight := max(a.height-2, 1)

	// Active view content (placeholder until sub-models are wired)
	content := a.renderActiveView(contentHeight)

	return statusBar + "\n" + content + "\n" + helpBar
}

// renderStatusBar builds the top status bar based on active view.
func (a App) renderStatusBar() string {
	data := components.StatusBarData{
		Repo: a.repo,
		PR:   a.pr,
		View: a.activeView.String(),
	}

	switch a.activeView {
	case ViewCommentsList, ViewCommentsExpand:
		if a.comments != nil {
			right := ""
			// Show active file filter indicator.
			if a.activeView == ViewCommentsList && a.commentsList.filterFile != "" {
				right += styles.BadgeYellow.Render("filter: "+a.commentsList.filterFile) + "  "
			}
			if a.comments.UnresolvedCount > 0 {
				right += styles.BadgeRed.Render(
					formatCount(a.comments.UnresolvedCount, "unresolved"))
			}
			if a.comments.ResolvedCount > 0 {
				if right != "" {
					right += "  "
				}
				right += styles.StatusBarDim.Render(
					formatCount(a.comments.ResolvedCount, "resolved"))
			}
			// Show "Thread X of Y" in expanded view.
			if a.activeView == ViewCommentsExpand && a.commentsExpanded.ThreadCount() > 0 {
				if right != "" {
					right += "  "
				}
				right += styles.StatusBarDim.Render(
					fmt.Sprintf("Thread %d of %d",
						a.commentsExpanded.ThreadIndex()+1,
						a.commentsExpanded.ThreadCount()))
			}
			data.Right = right
		}

	case ViewChecksList, ViewChecksLog, ViewWatch:
		if a.checks != nil {
			data.Left = styles.StatusBarDim.Render("HEAD: " + truncateSHA(a.checks.HeadSHA))
			right := ""
			if a.checks.PassCount > 0 {
				right += styles.BadgeGreen.Render(
					formatCount(a.checks.PassCount, "passed"))
			}
			if a.checks.FailCount > 0 {
				if right != "" {
					right += "  "
				}
				right += styles.BadgeRed.Render(
					formatCount(a.checks.FailCount, "failed"))
			}
			data.Right = right
		}

	case ViewStatus:
		badge, badgeColor := a.status.mergeReadyBadge()
		data.RightBadge = badge
		data.BadgeColor = badgeColor

	case ViewResolve:
		if a.comments != nil {
			right := ""
			sel := a.resolve.selectedCount()
			if sel > 0 {
				right += lipgloss.NewStyle().Foreground(lipgloss.Color(string(styles.Green))).
					Render(fmt.Sprintf("%d selected", sel))
				right += "  "
			}
			right += styles.StatusBarDim.Render(
				fmt.Sprintf("of %d unresolved", a.comments.UnresolvedCount))
			data.Left = styles.StatusBarDim.Render("resolve mode")
			data.Right = right
		} else {
			data.RightBadge = "RESOLVE"
			data.BadgeColor = lipgloss.Color(string(styles.Yellow))
		}
	}

	return components.RenderStatusBar(data, a.width)
}

// renderHelpBar builds the bottom help bar with context-sensitive key bindings.
func (a App) renderHelpBar() string {
	var bindings []components.KeyBinding
	switch a.activeView {
	case ViewCommentsList:
		bindings = components.CommentsListKeys()
	case ViewCommentsExpand:
		bindings = components.CommentsExpandedKeys()
	case ViewChecksList:
		bindings = components.ChecksListKeys()
	case ViewChecksLog:
		bindings = components.ChecksLogKeys()
	case ViewWatch:
		bindings = components.ChecksWatchKeys()
	case ViewResolve:
		bindings = components.ResolveKeys()
	case ViewStatus:
		bindings = components.StatusKeys()
	}
	return components.RenderHelpBar(bindings, a.width)
}

// renderActiveView renders the content area for the current view.
// Returns a string sized to fill contentHeight lines.
func (a App) renderActiveView(contentHeight int) string {
	// Sub-models with real views.
	switch a.activeView {
	case ViewCommentsList:
		return a.commentsList.View()
	case ViewCommentsExpand:
		return a.commentsExpanded.View()
	case ViewChecksList:
		return a.checksList.View()
	case ViewChecksLog:
		return a.checksLog.View()
	case ViewResolve:
		return a.resolve.View()
	case ViewStatus:
		return a.status.View()
	case ViewWatch:
		return a.watcher.View()
	}

	// Placeholder text for views not yet wired.
	placeholder := "  [Unknown View]"

	content := styles.StatusBarDim.Render(placeholder)

	// Pad to fill content area height.
	if contentHeight > 1 {
		content += strings.Repeat("\n", contentHeight-1)
	}
	return content
}

// SetComments updates the shared comments data and rebuilds the comments list.
func (a *App) SetComments(c *domain.CommentsResult) {
	a.comments = c
	if c != nil {
		a.commentsList = newCommentsListModel(c.Threads)
		a.resolve = newResolveModel(c.Threads)
	}
	a.status.comments = c
}

// SetChecks updates the shared checks data and rebuilds the checks list.
func (a *App) SetChecks(c *domain.ChecksResult) {
	a.checks = c
	if c != nil {
		a.checksList = newChecksListModel(c.Checks)
	}
	a.status.checks = c
}

// SetResolver sets the callback function for resolving threads.
func (a *App) SetResolver(fn func(threadID string) error) {
	a.resolveFunc = fn
}

// SetWatchFetch configures the watcher model with a fetch function and interval.
func (a *App) SetWatchFetch(fn watchFetchFunc, interval time.Duration) {
	a.watcher = newWatcherModel(interval)
	a.watcher.fetchFn = fn
}

// SetReviewWatch configures the review-await phase on the watcher.
// baselineHash is a fingerprint taken before CI watch started; if the
// review-phase snapshot differs, activity happened during CI.
func (a *App) SetReviewWatch(fn ReviewPollFunc, timeout time.Duration, baselineHash string) {
	a.watcher.awaitReview = true
	a.watcher.reviewFetchFn = fn
	a.watcher.reviewTimeout = timeout
	a.watcher.baselineHash = baselineHash
}

// SetStatusTransition enables automatic transition from watch → status view
// when the watcher reaches a terminal state.
func (a *App) SetStatusTransition(enabled bool) {
	a.watcher.statusTransition = enabled
}

// SetReviews updates the shared reviews data.
func (a *App) SetReviews(r []domain.Review) {
	a.reviews = r
	a.status.reviews = r
}

// SetSolo enables solo mode — skips approval requirement for merge readiness.
func (a *App) SetSolo(solo bool) {
	a.status.solo = solo
}

// SetAsyncFetch configures async data fetching — TUI launches immediately,
// data loads progressively via Init() commands.
func (a *App) SetAsyncFetch(comments FetchCommentsFunc, checks FetchChecksFunc, reviews FetchReviewsFunc) {
	if comments != nil {
		a.fetchCommentsFn = comments
		a.commentsLoading = true
	}
	if checks != nil {
		a.fetchChecksFn = checks
		a.checksLoading = true
	}
	if reviews != nil {
		a.fetchReviewsFn = reviews
		a.reviewsLoading = true
	}
	a.status.loading = a.isLoading()
}

// isLoading returns true if any data is still being fetched.
func (a App) isLoading() bool {
	return a.commentsLoading || a.checksLoading || a.reviewsLoading
}

// ActiveView returns the current active view.
func (a App) ActiveView() View {
	return a.activeView
}

// Width returns the current terminal width.
func (a App) Width() int {
	return a.width
}

// Height returns the current terminal height.
func (a App) Height() int {
	return a.height
}

// formatCount returns "N label" (e.g. "5 unresolved").
func formatCount(n int, label string) string {
	return fmt.Sprintf("%d %s", n, label)
}

// truncateSHA returns the first 7 chars of a SHA.
func truncateSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
