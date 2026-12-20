package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Drive the requested update against an isolated Git ref with real signatures.
func TestSignedHistory(t *testing.T) {
	for _, tool := range []string{"git", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("requires %s", tool)
		}
	}
	dir := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %s %v", name, args, out, err)
		}

		return strings.TrimSpace(string(out))
	}
	git := func(args ...string) string { return run("git", args...) }
	key := filepath.Join(dir, "key")
	run("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	allowed := filepath.Join(dir, "allowed")
	if err = os.WriteFile(allowed, append([]byte("test@example.org "), pub...), 0o600); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.email", "test@example.org")
	git("config", "user.name", "Test")
	git("config", "gpg.format", "ssh")
	git("config", "user.signingkey", key)
	git("config", "gpg.ssh.allowedSignersFile", allowed)
	add := func(msg string) string {
		git("commit", "-q", "-S", "--allow-empty", "-m", msg)

		return git("rev-parse", "HEAD")
	}
	base := add("C")
	git("switch", "-q", "-c", "feature")
	mid, head := add("D"), add("E")
	f := example(base, mid, head)
	if err = f.client().merge(options{base: "main", apply: head}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(f.updates) != 1 {
		t.Fatal(f.updates)
	}
	fields := strings.Fields(f.updates[0])
	ref := strings.TrimPrefix(fields[3], "repos/org/repo/git/")
	oid := strings.TrimPrefix(fields[7], "sha=")
	git("merge-base", "--is-ancestor", ref, oid)
	git("update-ref", ref, oid, base)
	if got := git("rev-list", "--reverse", "main"); got != strings.Join([]string{base, mid, head}, "\n") {
		t.Fatal(got)
	}
	for _, id := range []string{base, mid, head} {
		git("verify-commit", id)
	}
}
