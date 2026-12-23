---
name: gh-ghent
description: >
  Structured GitHub PR state for AI coding agents. Use for PR readiness,
  CI failure diagnosis, unresolved review threads, bounded review waiting,
  bot-review triage, and safe stale-review dismissal. Trigger immediately
  after PR creation and again after every review-fix push. Default path is
  `gh ghent status --await-review --logs --format json --no-tui`; only drop
  to narrower commands when status already tells you what to do next.
---

# gh-ghent — Agentic PR Monitoring

**Prerequisite:** `gh extension install indrasvat/gh-ghent` — or, with no `gh`
(cloud session, CI), the prebuilt binary run as `gh-ghent` (see
[Cloud sessions](#cloud-sessions-no-gh-vault-tokens)).

**All commands take:** `--format json --no-tui`

**PR selection:** run from the PR branch's checkout and ghent finds the open PR
itself. Otherwise pass `--pr <N>`, `--pr <branch>`, or `--pr <fork-owner>:<branch>`.
(Needs gh-ghent v0.12+; older versions require `--pr <N>`.)

Working in another repo? Add `-R owner/repo` to every command (see
[Targeting another repository](#targeting-another-repository)).

## First Command After PR Creation Or Review-Fix Push

```bash
gh ghent status --await-review --solo --logs --format json --no-tui
# Not on the PR branch, or another repo: add --pr <N|branch|owner:branch> and/or -R owner/repo
```

This is the **single blessed command** for PR review handling.
Use it:

- immediately after PR creation
- again after **every push** that addresses review or CI feedback

Use narrower commands (`comments`, `checks`, `resolve`, `reply`, `dismiss`) only when:

- the user asked for a narrow operation directly
- `status` already identified the next specific action
- `status` failed and you need targeted fallback inspection

It waits for CI, performs bounded review monitoring, and returns everything in one response:

- threads with `is_bot`
- checks with log excerpts
- reviews
- `review_monitor` with per-bot `reviewers`
- `is_merge_ready`, GitHub’s `merge_state`, and named `blockers`

**Drop `--solo`** for org repos with required review policies.
**Always include `--await-review`** when review comments may still arrive.
`--await-review` requires a Codex state comment to report completion for the current head
when that comment exists. Without it, the monitor uses Codex’s PR body and reaction signals
alongside thread and review activity. A pending CodeRabbit commit status also keeps the
monitor waiting. Read the final JSON document on stdout and progress events on stderr.
A review timeout adds `review_pending` to `blockers`.
**Do not switch to bare `--watch`** after the first cycle if review comments still matter — `--watch` is CI-only and can miss follow-up bot comments.
**Drop `--logs`** only on narrow re-checks where CI failure detail is definitely not needed.

## Targeting another repository

By default ghent targets the repo of the current checkout. To work on a PR in
another repo — no checkout needed — pass `-R owner/repo` to every command:

```bash
gh ghent status -R oven-sh/bun --pr <N> --await-review --logs --format json --no-tui
```

`--pr` picks the PR in that repo. A number always works. A branch name works
too, and ghent looks the PR up by head branch, filtered by head owner:

```bash
gh ghent status -R oven-sh/bun --pr my-branch ...              # PR from oven-sh/bun:my-branch
gh ghent status -R oven-sh/bun --pr my-fork:my-branch ...      # PR opened from a fork
```

Different forks can share a branch name, so a bare branch means "head owned
by the repo owner". For a PR from a fork, always say whose fork. ghent never
takes a first match: no open PR, or more than one, is an error naming what
to pass instead.

Repo resolution order: `-R` flag beats the `GH_REPO` environment variable,
which beats the git remote. `GH_REPO` is handy for a whole session aimed at
one foreign repo:

```bash
export GH_REPO=oven-sh/bun
gh ghent status --pr <N> --await-review --logs --format json --no-tui
```

Do not use `GH_GHENT_REPO` for this — that variable is unrelated (it
overrides the release repo in `install.sh`).

## Cloud sessions (no gh, vault tokens)

```bash
curl -fsSL https://raw.githubusercontent.com/indrasvat/gh-ghent/main/install.sh | bash   # → ~/.local/bin/gh-ghent
export GH_TOKEN=...                      # or GITHUB_TOKEN; no gh auth login needed
export GH_GHENT_AUTH_SCHEME=bearer       # only if a vault/proxy swaps the real token into Bearer headers only
gh-ghent status --await-review --solo --logs --format json --no-tui
```

Branch on the error text (all exit `2`):

- `No GitHub token found` — set `GH_TOKEN`. A token is required even for public repos.
- `GitHub rejected the token (401 ...)` — behind a Bearer-only vault, set `GH_GHENT_AUTH_SCHEME=bearer`; otherwise the token is wrong.
- `GitHub denied the request (403: ...)` — token valid, missing a permission. Don't retry; report it.

If `checks.fallback` is present, check runs were denied (fine-grained token on a
private repo) and checks came from Actions jobs + commit statuses. Third-party
check runs and annotations are missing, so `is_merge_ready` stays false. Don't
call CI green on that alone; ask for a token with Checks access or check the PR page.

## Response Shape (status)

```json
{
  "is_merge_ready": false,
  "merge_state": "BLOCKED",
  "blockers": ["unresolved_threads", "changes_requested"],
  "comments": {
    "threads": [{"id": "PRRT_...", "path": "foo.go", "line": 42,
                  "comments": [{"author": "coderabbitai", "is_bot": true, "body": "..."}]}],
    "unresolved_count": 2,
    "bot_thread_count": 2,
    "unanswered_count": 1
  },
  "checks": {
    "overall_status": "pass",
    "checks": [{"name": "CI", "conclusion": "success", "annotations": [], "log_excerpt": ""}]
  },
  "reviews": [{"author": "alice", "state": "APPROVED"}],
  "stale_reviews": [{"id": "PRR_...", "author": "coderabbitai", "state": "CHANGES_REQUESTED", "commit_id": "abc123", "is_stale": true}],
  "review_monitor": {
    "phase": "settled",
    "confidence": "high",
    "activity_count": 3,
    "wait_seconds": 154,
    "reviewers": [{"bot": "codex", "head_reviewed": "abc123", "status": "completed"}]
  }
}
```

## Decision Order

Act on the **first matching** condition — fix it, then re-run status:

1. **Exit code 2** → auth / rate limit / not-found error. Fix credentials.
2. **`checks.overall_status == "failure"`** → Fix CI. Log excerpts and annotations are inline.
3. **`checks.overall_status == "pending"`** → Re-run the **same** `status --await-review` command. Do not switch to `--watch` while review comments may still appear.
4. **`comments.unresolved_count > 0`** → Read each thread to its last comment, fix the code, push, then [answer it](#answer-review-threads). Never clear the count with `resolve --all`: it closes threads nobody answered. If the last comment is already your answer, do not reply again; when only such threads are left, stop and report that they wait on the reviewer.
5. **`stale_reviews | length > 0`** → Dismiss only those stale blockers: `gh ghent dismiss --pr <N> --message "superseded by current HEAD"` (optionally `--bots-only`).
6. **`review_monitor.phase == "timeout"` or `review_monitor.confidence == "low"`** → Treat result as provisional. If you just pushed fixes, re-run the **same** `status --await-review` command after the push settles.
7. **`is_merge_ready == true` and `review_monitor.confidence != "low"`** → Merge / stop.

## Anti-Footgun Rule

When review comments may still arrive:

- use `gh ghent status --await-review ...`
- after every fix push, use `gh ghent status --await-review ...` again
- do **not** start with `comments` or `checks` if a full PR-state decision is needed
- do **not** switch to `gh ghent checks --watch`
- do **not** switch to `gh ghent status --watch`

Bare `--watch` is only for CI-only waiting when review state is irrelevant.

## Answer Review Threads

**1. Find the open threads.** `status` already returned them in `comments.threads[]`. Otherwise:

```bash
gh ghent comments --pr <N> --format json --no-tui | jq '.threads[]? | {id, path, line, first: .comments[0].body, last_author: .comments[-1].author, last: .comments[-1].body, draft: .comments[-1].is_pending}'
```

`id` (`PRRT_...`) is what `--thread` takes, never a `PRRC_...` id, a number or a URL.
`draft: true` means your last comment is unpublished, so it is not an answer yet.
Without the pipe, `comments` exits 1 when threads are open; that is not an error unless stdout is empty.

**2. Answer.** Pick one:

```bash
# Answer, keep the thread open
gh ghent reply --pr <N> --thread PRRT_... --body 'Which timeout do you mean?' --format json --no-tui

# Answer and resolve
gh ghent reply --pr <N> --thread PRRT_... --body 'Fixed in abc1234.' --resolve --format json --no-tui

# Same, for several lines or any quotes, backticks or $
gh ghent reply --pr <N> --thread PRRT_... --resolve --format json --no-tui --body-file - <<'EOF'
Fixed in abc1234: `parse()` now returns "not found".
EOF

# Resolve without a comment
gh ghent resolve --pr <N> --thread PRRT_... --format json --no-tui
```

Exit 0 means posted. `url` is the reply; `resolved.is_resolved` appears with `--resolve`.
There is no need to check again. The number of comments in a thread makes no difference.

**3. If the reply fails**, do not just run it again:

| Exit and message | Posted? | Do |
|------------------|---------|----|
| 1 `not found` / `cannot reply` | no | Fix the id or `--pr`; if you cannot reply, stop |
| 2 `unsubmitted (pending) review` | no | Stop and tell the user. The review may hold their drafts, so never submit or delete it unasked |
| 2 `Rate limit exceeded. Resets at ...` | no | Run the same command after that time |
| 2 `GitHub denied the request (403: ...)` | no | Stop: the token lacks a permission |
| 2 `may have been posted` | unknown | Run the command in the message (without `gh`: `gh-ghent comments`, but if the thread is not listed it is resolved: do not reply again, report it). Reply not there: reply again. There, and you used `--resolve`: run the `resolve` command above |
| 1 `reply posted` | yes | Never reply again: only the printing failed |
| 4 `resolve failed` | yes | Run the `resolve` command above; never reply again |

After answering, run the `status --await-review` command again.
More (resolved and outdated threads, drafts, ids from URLs): [Review Threads](references/review-threads.md).

## Solo Mode

Add `--solo` only when the repo owner is the authenticated user on a personal (non-org) repo.
Never auto-add for org repos. If merge readiness is false only because approval is missing
on a personal repo, retry with `--solo`.

## Commands

| Command | Purpose | Key Flags |
|---------|---------|-----------|
| `status` | Full PR status + merge readiness | `--logs`, `--watch`, `--await-review`, `--quiet`, `--compact`, `--solo` |
| `comments` | Unresolved review threads | `--bots-only`, `--humans-only`, `--unanswered`, `--group-by` |
| `checks` | CI status + annotations | `--logs`, `--watch` |
| `resolve` | Resolve/unresolve threads | `--thread`, `--all`, `--file`, `--author`, `--unresolve`, `--dry-run` |
| `reply` | Reply to a thread | `--thread`, `--body`, `--body-file`, `--resolve` |
| `dismiss` | Dismiss stale blocking reviews only | `--review`, `--author`, `--bots-only`, `--message`, `--dry-run` |

Default for agents: start with `status`, not `comments` or `checks`.

## Exit Codes

| Command | 0 | 1 | 2 | 3 | 4 |
|---------|---|---|---|---|---|
| `status` | merge-ready | not ready | error | — | — |
| `comments` | no unresolved | has unresolved | error | — | — |
| `checks` | all pass | failure | error | pending | — |
| `resolve` | all success | partial failure | total failure | — | — |
| `reply` | posted | not posted: no such thread, or cannot reply (unless it says `reply posted`) | not posted, or unclear (read the message) | — | posted, resolve failed |
| `dismiss` | all dismissed / no-op / dry-run success | partial dismissal failure | total dismissal failure | — | — |

Otherwise exit 2 = auth failure, rate limit, or resource not found.

## Other Patterns

```bash
# Merge-readiness gate (silent exit 0 if ready, exit 1 + full output if not)
gh ghent status --pr <N> --quiet --solo

# Drill-down: bot threads only
gh ghent comments --pr <N> --bots-only --unanswered --format json --no-tui

# Group by file for batch fixing
gh ghent comments --pr <N> --group-by file --format json --no-tui

# Compact status (minimal tokens for polling loops)
gh ghent status --pr <N> --compact --format json --no-tui

# Clear stale blocking bot reviews after a superseding push
gh ghent dismiss --pr <N> --bots-only --message "superseded by current HEAD" --format json --no-tui
```

## References

- [Review Threads](references/review-threads.md) — which command, which id, what to do when a reply fails
- [Command Reference](references/command-reference.md) — all flags, full output schemas
- [Agent Workflows](references/agent-workflows.md) — step-by-step patterns
- [Exit Codes](references/exit-codes.md) — branching logic
- [Review Cycle Example](examples/review-cycle.md) — read, fix, answer and resolve walkthrough
- [CI Monitor Example](examples/ci-monitor.md) — watch CI, extract errors, fix, re-check
