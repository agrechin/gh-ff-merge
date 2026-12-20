# gh-ff-merge

Fast-forward a GitHub pull request without changing any commit IDs or signatures.
The command previews by default and requires the exact reviewed head SHA to update the branch.

GitHub has no native `--ff-only` option for pull requests.
The [pull request merge API](https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request) and [`gh pr merge`](https://cli.github.com/manual/gh_pr_merge) support merge, squash and rebase.
This extension instead advances the base branch to the existing PR head.

```text
Before   A ─ B ─ C ─ D ─ E       main at C, feature at E
After    A ─ B ─ C ─ D ─ E       main and feature at E
```

## Why fast-forward a pull request?

When the PR already extends `main` in a straight line, moving `main` from C to E is enough.
If the branches diverge, the extension stops.

- **Preserve signatures.** A signature covers a specific commit. GitHub's
  [Rebase and merge](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/incorporating-changes-from-a-pull-request/about-pull-request-merges#rebase-and-merge-your-commits)
  creates new commits with new IDs. A fast-forward keeps the exact commits
  that the authors signed and reviewers inspected.
- **Keep changes separate.** Suppose D refactors a parser and E fixes a bug.
  Squashing them leaves one combined diff on `main`. Keeping both lets
  developers and AI agents trace the fix to its own message and diff, bisect
  a regression, or revert the fix independently.
- **Keep history linear.** A merge commit preserves both signed commits and
  records the PR boundary. Here it would add a two-parent commit with the
  same files as E. The tip of `main` would have a different SHA from the
  reviewed head, and `git log --first-parent main` would skip D and E.
- **Make the checks repeatable.** A manual push to `main` can produce the same
  history, but it's easy to skip a signature check or push a local tip that differs
  from the PR. The extension checks the PR and every new commit before
  [updating the remote branch](cmd/gh-ff-merge/merge.go) through `gh`.

Two open GitHub Community discussions cover this gap.

- [#4618 proposes a fast-forward-only merge option for pull requests.](https://github.com/orgs/community/discussions/4618)
- [#5524 asks GitHub to preserve commits when the PR is already based on the latest target commit.](https://github.com/orgs/community/discussions/5524)

## Comparison

| Tool | How it updates the branch | What the operator controls |
| --- | --- | --- |
| **agrechin/gh-ff-merge** | GitHub API through `gh` | Preview by default. Requires an explicit reviewed SHA, a clean PR and a linear chain of GitHub-verified commits. |
| [Dekker1/gh-ff-merge](https://github.com/Dekker1/gh-ff-merge) | GitHub API, no checkout | Optional dry run and branch deletion. Preserves signatures. Leaves signature requirements to repository policy. |
| [thoran/gh-ff-merge](https://github.com/thoran/gh-ff-merge) | Local Git fast-forward and push to origin | Checks the current local branch against the PR head. Supports deleting the branch after merging. Requires Ruby. |
| [simnalamburt/ff-for-github](https://github.com/simnalamburt/ff-for-github) | Browser extension using GitHub's API | Offers a browser button for PRs and comparisons. Uses a personal access token. |
| [GitHub Rebase and merge](https://docs.github.com/en/authentication/managing-commit-signature-verification/about-commit-signature-verification#signature-verification-for-rebase-and-merge) | Replays commits onto the base | Native PR workflow. Rewritten commits lose the original signatures. |

The three CLI extensions share the command name `gh ff-merge`.
**Their write defaults differ.**

## Install from GitHub

Use the [GitHub CLI](https://cli.github.com/). Check the active account and
make sure another extension hasn't already registered `gh ff-merge`.

```sh
gh auth status
gh extension list
```

### Install a prebuilt binary

GoReleaser builds the following 64-bit binaries for each release.

| Operating system | x86-64 (`amd64`) | ARM64 (`arm64`) |
| --- | --- | --- |
| Windows | Intel and AMD PCs | Windows on Arm |
| Linux | x86-64 PCs and servers | ARM64 servers and devices |
| macOS | Intel Macs | Apple silicon Macs |

[`gh extension install`](https://cli.github.com/manual/gh_extension_install) downloads a binary from the [latest release](https://github.com/agrechin/gh-ff-merge/releases).
It does not compile Go source.
If there is no release yet or your platform is missing, [build from source](#build-from-source).

```sh
gh extension install agrechin/gh-ff-merge
gh ff-merge --version
gh ff-merge --help
```

You can also use the full URL, `gh extension install https://github.com/agrechin/gh-ff-merge`.
To pin a release, replace `TAG` with the tag you reviewed.

```sh
gh extension install agrechin/gh-ff-merge --pin TAG
```

### Use `gh pr ff-merge` as an alias

After installing the extension, set up a [GitHub CLI alias](https://cli.github.com/manual/gh_alias_set)
once per machine to run it alongside other `gh pr` commands.

```sh
gh alias set "pr ff-merge" ff-merge
gh pr ff-merge --version
```

You can use `gh pr ff-merge` in place of `gh ff-merge` in every example below.
Both commands preview by default. To remove just the alias, run
`gh alias delete "pr ff-merge"`.

### Upgrade

Running `gh extension install` again leaves the installed version unchanged.
Use [`gh extension upgrade`](https://cli.github.com/manual/gh_extension_upgrade) to
update to the latest release, then check the installed version.

```sh
gh extension upgrade ff-merge
gh ff-merge --version
```

To check for an update without installing it, run `gh extension upgrade ff-merge --dry-run`.

### Build from source

<details>
<summary>Show build instructions for Windows, macOS and Linux</summary>

Use the Go version in [go.mod](go.mod).
Clone the repository and review the code before building.

```sh
gh repo clone agrechin/gh-ff-merge
cd gh-ff-merge
```

On Windows, build and run the executable directly from PowerShell.

```powershell
go test ./...
go build -buildvcs=false -trimpath -o gh-ff-merge.exe ./cmd/gh-ff-merge
.\gh-ff-merge.exe --help
```

On macOS or Linux, install the local build as a GitHub CLI extension.

```sh
go test ./...
go build -buildvcs=false -trimpath -o gh-ff-merge ./cmd/gh-ff-merge
gh extension install .
gh ff-merge --help
```

With [Task](https://taskfile.dev/) installed, `task install` builds and installs
the extension. Local installs link to this directory. Keep it in place.
To uninstall this copy, run `gh extension remove ff-merge`.

</details>

## Preview and apply

```sh
gh ff-merge                                    # current branch's PR
gh ff-merge 42                                 # current repository
gh ff-merge https://github.com/OWNER/REPO/pull/42
gh ff-merge 42 -R OWNER/REPO --base main --dry-run
```

Check the repository, target branch, reviews and exact commit ID. To
[watch required CI checks](https://cli.github.com/manual/gh_pr_checks) separately, run

```sh
gh pr checks 42 -R OWNER/REPO --required --watch
```

Confirm the expected test jobs ran for the revision you reviewed. When ready,
replace `FULL_REVIEWED_HEAD_SHA` with the 40-character SHA you approved.

```sh
gh ff-merge 42 -R OWNER/REPO --base main --apply FULL_REVIEWED_HEAD_SHA
```

Use the same target flags on both calls. The expected branch defaults to
`main`. For GitHub Enterprise, set `GH_HOST` to the host in the PR URL.
With a URL or `-R OWNER/REPO` and a number you can run from outside a checkout.

## Does the extension verify that tests passed?

**It does not run tests or inspect individual CI results.** It requires GitHub
to report `mergeable_state: clean`. A PR can be clean even if the repository
has no test workflow. The extension also does not count approvals or enforce a
list of trusted signers.

Configure [branch protection](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)
to require the checks and reviews you need. GitHub accepts skipped and neutral
results for required checks, so make sure your CI reports a failure if a
mandatory test suite did not run.

## What the extension verifies

1. Check the repository, PR number and target branch. The PR must be open,
   unmerged and out of draft.
2. [Compare the exact base and head SHAs](https://docs.github.com/en/rest/commits/commits#compare-two-commits)
   across all pages. Each new commit must have the previous SHA as its only
   parent and GitHub must report `verification.verified=true`. The first parent
   must be the base. The final commit must be the requested head.
3. Stop on any merge state other than `clean`. If it is `unknown`, wait for
   GitHub to finish computing it and rerun the command.
4. On `--apply`, confirm the head SHA, read the PR again, and stop on changes
   to the base SHA, head SHA, target or eligibility. Send a single
   [reference update](https://docs.github.com/en/rest/git/refs#update-a-reference)
   with the reviewed head SHA and `force: false`. Check the returned ref and SHA.

**This writes directly to the base ref.** It needs PR read and contents write
permissions. Workflow changes may need additional permissions. Use an account
without bypass privileges. Branch rules may reject the update. Use the native
queue on branches that require a merge queue.

GitHub enforces fast-forward ancestry at write time, but the last PR read and
the update are separate operations. A final change to the PR or its reviews can
race the write. The command never substitutes a newer head. If the result is
unclear, the extension does not retry. Inspect the remote branch before
trying again.

GitHub controls whether and when the PR is marked merged. The extension
never closes a PR, deletes a branch or changes a local checkout.

## Acknowledgments

The API approach was inspired by [ff-for-github](https://github.com/simnalamburt/ff-for-github/blob/0ed0cd50cec6461aa9aa17f645e2da8f42a5fd44/entrypoints/background.ts).

[MIT license](LICENSE)
