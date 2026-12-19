# Task 040 · Trustworthy status and review monitoring

**Status** IN PROGRESS · **Issue** #26

`status` includes GitHub’s merge state and a list of blockers. Readiness considers
check runs and commit statuses, the latest submitted decision per reviewer, and
branch policy. When GitHub has yet to compute a merge state, ghent retries once.

`status --await-review` uses Codex’s top-level state comment to associate a
completion with the current head. Pending CodeRabbit statuses are part of the
bounded review phase. JSON output places one compact document on stdout and typed
progress on stderr. See the [command reference](../../skill/references/command-reference.md)
for the fields and exit-code contract.
