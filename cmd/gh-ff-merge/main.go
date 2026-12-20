// gh-ff-merge fast-forwards a GitHub pull request to its reviewed, signed head.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var errInput = errors.New("invalid arguments")

const usage = `Usage: gh ff-merge [PR_NUMBER | PR_URL] [-R OWNER/REPO] [--base BRANCH] [--dry-run | --apply HEAD_SHA]

Preview a signed, linear fast-forward. Without a PR, use the current branch's PR.
Only --apply writes to the remote. Supply the full reviewed head SHA.

  gh ff-merge --version
  gh ff-merge 42
  gh ff-merge -R owner/repo 42 --base main --dry-run
  gh ff-merge 42 --apply FULL_REVIEWED_HEAD_SHA
`

const usageExit = 2

// Set by the release build via -ldflags.
var (
	version   = "dev"
	commit    = "none"    //nolint:gochecknoglobals // Set by the linker.
	buildTime = "unknown" //nolint:gochecknoglobals // Set by the linker.

	shaPattern  = regexp.MustCompile("^[0-9a-f]{40}$")
	repoPattern = regexp.MustCompile("^[A-Za-z0-9-]+/[A-Za-z0-9_.-]+$")
	hostPattern = regexp.MustCompile("^[A-Za-z0-9.-]+$")
)

type options struct {
	repo, base, apply, pr string
}

func parse(args []string, out io.Writer) (options, error) {
	var o options
	flags := flag.NewFlagSet("gh ff-merge", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() { _, _ = fmt.Fprint(out, usage) }
	flags.StringVar(&o.repo, "repo", "", "")
	flags.StringVar(&o.repo, "R", "", "")
	flags.StringVar(&o.base, "base", "main", "")
	flags.StringVar(&o.apply, "apply", "", "")
	dry := flags.Bool("dry-run", false, "")
	// Accept options on either side of the PR number.
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	if flags.NArg() > 0 {
		o.pr = flags.Arg(0)
		if o.pr == "" {
			return o, fmt.Errorf("%w: empty PR argument", errInput)
		}
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return o, err
		}
		if flags.NArg() != 0 {
			return o, fmt.Errorf("%w: expected a single PR number or URL", errInput)
		}
	}
	var applySet bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "apply" {
			applySet = true
		}
	})
	if applySet && (*dry || !shaPattern.MatchString(o.apply)) {
		return o, fmt.Errorf("%w: --apply requires a full 40-character head SHA and cannot be used with --dry-run", errInput)
	}
	if o.base == "" {
		return o, fmt.Errorf("%w: expected a base branch", errInput)
	}

	return o, nil
}

// gh runs without a shell and keeps authentication inside the GitHub CLI.
type runner func(dst any, args ...string) error

func gh(dst any, args ...string) error {
	const timeout = 90 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...) // #nosec G204 -- fixed executable and subcommands, separate validated arguments.
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("gh %s: %w", args[0], err)
	}
	if err = json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("invalid gh %s response: %w", args[0], err)
	}

	return nil
}

type target struct {
	host, repo string
	number     int
}

func resolve(run runner, o options, host string) (target, error) {
	if host == "" {
		host = "github.com"
	}
	t := target{host: host, repo: o.repo}
	var result struct{ URL string }
	if o.pr == "" {
		if t.repo != "" {
			return t, fmt.Errorf("%w: specify a PR number with -R", errInput)
		}
		if err := run(&result, "pr", "view", "--json", "url"); err != nil {
			return t, err
		}
		o.pr = result.URL
	}
	if strings.HasPrefix(o.pr, "https://") {
		u, err := url.Parse(o.pr)
		if err != nil || u.User != nil || !strings.EqualFold(u.Host, host) {
			return t, fmt.Errorf("%w: PR URL must match GH_HOST (default github.com)", errInput)
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) != 4 || parts[2] != "pull" {
			return t, fmt.Errorf("%w: expected https://HOST/OWNER/REPO/pull/NUMBER", errInput)
		}
		repo := parts[0] + "/" + parts[1]
		if t.repo != "" && !strings.EqualFold(t.repo, repo) {
			return t, fmt.Errorf("%w: PR URL conflicts with -R", errInput)
		}
		t.repo, o.pr = repo, parts[3]
	}
	n, err := strconv.Atoi(o.pr)
	if err != nil || n < 1 {
		return t, fmt.Errorf("%w: expected a positive PR number or HTTPS pull request URL", errInput)
	}
	t.number = n
	if t.repo == "" {
		if err := run(&result, "repo", "view", "--json", "url"); err != nil {
			return t, err
		}
		u, err := url.Parse(result.URL)
		if err != nil || u.Scheme != "https" || u.User != nil {
			return t, fmt.Errorf("%w: unexpected repository URL", errInput)
		}
		t.host, t.repo = u.Host, strings.Trim(u.Path, "/")
	}
	if !hostPattern.MatchString(t.host) || !repoPattern.MatchString(t.repo) ||
		strings.HasSuffix(t.repo, "/.") || strings.HasSuffix(t.repo, "/..") {
		return t, fmt.Errorf("%w: invalid GitHub host or OWNER/REPO", errInput)
	}

	return t, nil
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		_, _ = fmt.Fprintf(os.Stdout, "gh-ff-merge %s (%s, %s)\n", version, commit, buildTime)

		return
	}
	o, err := parse(os.Args[1:], os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gh ff-merge:", err)
		os.Exit(usageExit)
	}
	t, err := resolve(gh, o, os.Getenv("GH_HOST"))
	if err == nil {
		err = client{t, gh}.merge(o, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gh ff-merge:", err)
		os.Exit(1)
	}
}
