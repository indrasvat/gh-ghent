package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/indrasvat/gh-ghent/internal/formatter"
)

func newReplyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:         "reply",
		Annotations: map[string]string{needsPRAnnotation: "true"},
		Short:       "Reply to a review thread",
		Long: `Reply to a specific review thread on a pull request.

--thread takes a thread ID (PRRT_...): threads[].id from "gh ghent comments".
Give the body inline (--body) or, for several lines or any quotes, backticks
or $, from a file or stdin (--body-file). Markdown works in both.

A reply leaves the thread open. Add --resolve to also resolve it. Resolved and
outdated threads can be answered too; a reply does not reopen them.

If it fails:
  exit 1  not posted (thread not found, you cannot reply to it, bad flags),
          unless the error says "reply posted"
  exit 2  not posted, unless the error says "may have been posted". Then run
          the command it gives, and reply again only if the reply is not there
  exit 4  posted, but not resolved: run "gh ghent resolve", do not reply again

GitHub refuses every reply while your account has a pending (unsubmitted)
review on the PR. It may hold someone's draft comments: ask before you submit
or discard it.`,
		Example: `  # Reply inline
  gh ghent reply --pr 42 --thread PRRT_abc123 --body "Fixed in latest commit"

  # Reply and resolve in one step (bot sweep workflow)
  gh ghent reply --pr 42 --thread PRRT_abc123 --body "Fixed" --resolve

  # Several lines, quotes or backticks: from stdin, with 'EOF' quoted
  gh ghent reply --pr 42 --thread PRRT_abc123 --body-file - <<'EOF'
  Fixed in abc1234: "not found" is now an error.
  EOF

  # From a file
  gh ghent reply --pr 42 --thread PRRT_abc123 --body-file response.md`,
		RunE: func(cmd *cobra.Command, args []string) error {
			threadID, err := cmd.Flags().GetString("thread")
			if err != nil {
				return err
			}

			body, err := resolveBody(cmd)
			if err != nil {
				return err
			}

			owner, repo, err := resolveRepo(Flags.Repo)
			if err != nil {
				return err
			}

			// Before posting, so that a bad --format cannot fail after the reply is up.
			f, err := formatter.New(Flags.Format)
			if err != nil {
				return err
			}

			ctx := cmd.Context()
			client := GitHubClient()

			result, err := client.ReplyToThread(ctx, owner, repo, Flags.PR, threadID, body)
			if err != nil {
				msg, _ := FormatError(err)
				fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
				// Exit code 1 for thread not found / can't reply
				if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "cannot reply") {
					os.Exit(1)
				}
				// Exit code 2 for other errors
				os.Exit(2)
			}

			// If --resolve, attempt to resolve the thread after successful reply.
			// GitHub's resolveReviewThread mutation is idempotent — it succeeds
			// on already-resolved threads, so no special "already resolved" handling needed.
			resolve, _ := cmd.Flags().GetBool("resolve")
			if resolve {
				resolveResult, resolveErr := client.ResolveThread(ctx, threadID)
				if resolveErr != nil {
					// Partial success: reply posted, resolve failed.
					result.ResolveError = resolveErr.Error()
					_ = f.FormatReply(os.Stdout, result)
					fmt.Fprintf(os.Stderr, "Warning: reply posted but resolve failed: %s\nDo not reply again. Retry only the resolve: gh ghent resolve --pr %d --thread %s\n", resolveErr, Flags.PR, threadID)
					os.Exit(4)
				}
				result.Resolved = resolveResult
			}

			if err := f.FormatReply(os.Stdout, result); err != nil {
				return fmt.Errorf("reply posted (%s), but its result could not be printed; do not reply again: %w", result.URL, err)
			}

			return nil
		},
	}

	cmd.Flags().String("thread", "", "thread ID to reply to: threads[].id from \"gh ghent comments\" (PRRT_...)")
	cmd.Flags().String("body", "", "reply body text (supports markdown)")
	cmd.Flags().String("body-file", "", "read reply body from file (use '-' for stdin)")
	cmd.Flags().Bool("resolve", false, "resolve the thread after posting the reply")
	_ = cmd.MarkFlagRequired("thread")

	return cmd
}

// resolveBody reads the reply body from --body or --body-file flags.
// The two flags are mutually exclusive; at least one must be set.
func resolveBody(cmd *cobra.Command) (string, error) {
	body, err := cmd.Flags().GetString("body")
	if err != nil {
		return "", err
	}
	bodyFile, err := cmd.Flags().GetString("body-file")
	if err != nil {
		return "", err
	}

	if body != "" && bodyFile != "" {
		return "", fmt.Errorf("--body and --body-file are mutually exclusive")
	}
	if body == "" && bodyFile == "" {
		return "", fmt.Errorf("either --body or --body-file is required")
	}

	if body != "" {
		return body, nil
	}

	// Read from file or stdin
	if bodyFile == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		return strings.TrimRight(string(data), "\n"), nil
	}

	data, err := os.ReadFile(bodyFile)
	if err != nil {
		return "", fmt.Errorf("read body file %q: %w", bodyFile, err)
	}
	return strings.TrimRight(string(data), "\n"), nil
}
