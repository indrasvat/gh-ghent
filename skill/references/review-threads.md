# Answering Review Threads

What the skill's short version leaves out about `comments`, `reply` and `resolve`.

## Which command

| You want | Command | Comment posted | Thread after |
|----------|---------|----------------|--------------|
| Answer, keep the discussion open | `reply` | yes | unchanged |
| Answer and close | `reply --resolve` | yes | resolved |
| Close without a word | `resolve --thread` | no | resolved |
| Reopen | `resolve --thread PRRT_... --unresolve` | no | open |

`resolve --all` also closes threads nobody has answered. Preview it with `--dry-run`.

Replying to a resolved or outdated thread works, and does not reopen it.

## Which id

`--thread` takes `threads[].id`, which starts with `PRRT_`. These are not
thread ids: `comments[].id` (`PRRC_...`), `comments[].database_id`, a comment URL.

From a comment URL (`...#discussion_r5029361481`) to its thread:

```bash
gh ghent comments --pr <N> --format json --no-tui \
  | jq -r '.threads[]? | select(any(.comments[]; .database_id == 5029361481)) | .id'
```

`comments` leaves out resolved threads. To list those, preview an unresolve:

```bash
gh ghent resolve --pr <N> --all --unresolve --dry-run --format json --no-tui
```

## What `comments` returns

- `comments[]` holds the whole thread, oldest first, however long it is.
  `comments[0]` is what was asked; `comments[-1]` is where the discussion stands.
- `is_outdated: true` means the code changed since. `line` is then often `0`:
  find the place with `comments[0].diff_hunk`.
- A comment on a whole file has `line: 1`.
- `is_pending: true` marks a draft in your own account's unsubmitted review.
  Nobody else can see it, and it does not count as an answer.

## When a reply fails

The table in [the skill](../SKILL.md#answer-review-threads) says what each failure means and what to do.

ghent never re-sends a reply by itself after a server error or a timeout.
v0.13.0 and older do, and can post it twice.

### Pending review

GitHub refuses every reply while the account behind the token has a review it
started and has not submitted. It is often a person's draft from the browser, so
retrying cannot help and discarding it deletes their comments. Show it and ask:

```bash
gh api repos/OWNER/REPO/pulls/<N>/reviews --paginate --jq '.[] | select(.state == "PENDING") | {id, body}'
```

Only after a clear yes, run one of these, then the reply again:

```bash
gh api -X POST repos/OWNER/REPO/pulls/<N>/reviews/<id>/events -f event=COMMENT   # publish the drafts
gh api -X DELETE repos/OWNER/REPO/pulls/<N>/reviews/<id>                         # delete the drafts
```
