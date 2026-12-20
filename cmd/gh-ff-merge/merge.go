package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

var errRefused = errors.New("fast-forward refused")

var errUpdate = errors.New("unexpected update response. Check the remote branch before retrying")

type client struct {
	target

	run runner
}

func (c client) api(dst any, path string, flags ...string) error {
	const prefixLen = 4
	args := make([]string, 0, prefixLen+len(flags))
	args = append(args, "api", "--hostname", c.host, "repos/"+c.repo+"/"+path)

	return c.run(dst, append(args, flags...)...)
}

type snapshot struct{ base, head, state string }

func (c client) readPR(branch string) (snapshot, error) {
	var pr struct {
		Number        int
		State         string
		Merged, Draft *bool
		MergeState    string `json:"mergeable_state"`
		Base          struct {
			Ref, SHA string
			Repo     struct {
				FullName string `json:"full_name"`
			}
		}
		Head struct{ SHA string }
	}
	if err := c.api(&pr, fmt.Sprintf("pulls/%d", c.number)); err != nil {
		return snapshot{}, err
	}
	if pr.Number != c.number || !strings.EqualFold(pr.Base.Repo.FullName, c.repo) {
		return snapshot{}, fmt.Errorf("%w: unexpected repository or PR", errRefused)
	}
	if pr.State != "open" || pr.Merged == nil || *pr.Merged || pr.Draft == nil || *pr.Draft {
		return snapshot{}, fmt.Errorf("%w: expected an open, unmerged, non-draft PR", errRefused)
	}
	if pr.Base.Ref != branch {
		return snapshot{}, fmt.Errorf("%w: PR targets %q, expected %q. Check --base", errRefused, pr.Base.Ref, branch)
	}
	if !shaPattern.MatchString(pr.Base.SHA) || !shaPattern.MatchString(pr.Head.SHA) {
		return snapshot{}, fmt.Errorf("%w: invalid base or head SHA", errRefused)
	}

	return snapshot{pr.Base.SHA, pr.Head.SHA, pr.MergeState}, nil
}

type comparison struct {
	Status  string
	Ahead   int  `json:"ahead_by"`
	Behind  *int `json:"behind_by"`
	Total   int  `json:"total_commits"`
	Commits []struct {
		SHA     string
		Parents []struct{ SHA string }
		Commit  struct {
			Verification struct {
				Verified bool
				Reason   string
			}
		}
	}
}

// Verify a single continuous chain, including across page boundaries.
func (c client) verify(s snapshot) (int, error) {
	previous := s.base
	seen, total := 0, 0
	for page := 1; ; page++ {
		var data comparison
		path := fmt.Sprintf("compare/%s...%s?per_page=100&page=%d", s.base, s.head, page)
		if err := c.api(&data, path); err != nil {
			return 0, err
		}
		switch data.Status {
		case "behind", "identical":
			return 0, fmt.Errorf("%w: base already contains this PR head", errRefused)
		case "ahead":
		default:
			return 0, fmt.Errorf("%w: cannot fast-forward (%q). Rebase, re-sign and review the PR", errRefused, data.Status)
		}
		if page == 1 {
			total = data.Ahead
		}
		if data.Behind == nil || *data.Behind != 0 || total <= 0 || data.Total != total || data.Ahead != total ||
			len(data.Commits) == 0 || len(data.Commits) > total-seen {
			return 0, fmt.Errorf("%w: incomplete or inconsistent GitHub comparison", errRefused)
		}
		for _, commit := range data.Commits {
			if !shaPattern.MatchString(commit.SHA) || len(commit.Parents) != 1 || commit.Parents[0].SHA != previous {
				return 0, fmt.Errorf("%w: merge commit or broken linear history at %q", errRefused, commit.SHA)
			}
			if v := commit.Commit.Verification; !v.Verified {
				return 0, fmt.Errorf("%w: GitHub did not verify %s (%q)", errRefused, commit.SHA, v.Reason)
			}
			previous = commit.SHA
			seen++
		}
		if seen == total {
			break
		}
	}
	if previous != s.head {
		return 0, fmt.Errorf("%w: comparison ended before the expected PR head", errRefused)
	}

	return seen, nil
}

func (c client) merge(o options, out io.Writer) error {
	before, err := c.readPR(o.base)
	if err != nil {
		return err
	}
	if o.apply != "" && before.head != o.apply {
		return fmt.Errorf("%w: PR head differs from the reviewed SHA. Preview again", errRefused)
	}
	_, _ = fmt.Fprintf(out, "https://%s/%s/pull/%d\nBase %q  %s\nHead         %s\n",
		c.host, c.repo, c.number, o.base, before.base, before.head)
	n, err := c.verify(before)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Linear fast-forward with %d GitHub-verified commit(s). Merge state: %s.\n", n, before.state)
	if before.state != "clean" {
		return fmt.Errorf("%w: GitHub does not report a clean PR. Check reviews, checks and rules, then retry", errRefused)
	}
	if o.apply == "" {
		_, _ = fmt.Fprintf(out, "Preview only. To update the remote branch, repeat with --apply %s\n", before.head)

		return nil
	}
	after, err := c.readPR(o.base)
	if err != nil {
		return err
	}
	if after != before {
		return fmt.Errorf("%w: PR changed during verification. Preview again", errRefused)
	}

	// GitHub enforces ancestry at write time. It cannot condition the update
	// on the PR state or previous branch SHA, so never substitute a newer head.
	parts := strings.Split(o.base, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	path := "git/refs/heads/" + strings.Join(parts, "/")
	var result struct {
		Ref    string
		Object struct{ SHA string }
	}
	_, _ = fmt.Fprintf(out, "Updating %q on %s/%s...\n", o.base, c.host, c.repo)
	err = c.api(&result, path, "--method", "PATCH", "-f", "sha="+before.head, "-F", "force=false")
	if err != nil {
		return fmt.Errorf("update unconfirmed. Check the remote branch and rules before retrying: %w", err)
	}
	if result.Ref != "refs/heads/"+o.base || result.Object.SHA != before.head {
		return errUpdate
	}
	_, _ = fmt.Fprintf(out, "GitHub confirmed %q at %s. Original commits preserved.\n", o.base, before.head)

	return nil
}
