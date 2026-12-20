package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

const (
	baseSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	midSHA  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	headSHA = "cccccccccccccccccccccccccccccccccccccccc"
	prURL   = "https://github.com/org/repo/pull/17"
)

func TestCLI(t *testing.T) {
	for _, args := range []string{"17 -R org/repo", "--repo org/repo 17 --dry-run", prURL, "17", "", "17 --apply " + headSHA} {
		t.Run(args, func(t *testing.T) {
			opts, err := parse(strings.Fields(args), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			run := func(dst any, args ...string) error {
				switch strings.Join(args, " ") {
				case "pr view --json url":
					return json.Unmarshal([]byte(`{"url":"`+prURL+`"}`), dst)
				case "repo view --json url":
					return json.Unmarshal([]byte(`{"url":"https://github.com/org/repo"}`), dst)
				default:
					t.Fatalf("unexpected arguments %v", args)
				}

				return nil
			}
			got, err := resolve(run, opts, "")
			if err != nil || got != (target{"github.com", "org/repo", 17}) || opts.base != "main" {
				t.Fatalf("%+v %v", got, err)
			}
			if (opts.apply == headSHA) != strings.Contains(args, "--apply") {
				t.Fatal("wrong write mode")
			}
		})
	}
}

func TestRejectArguments(t *testing.T) {
	for _, args := range []string{
		"--apply= 17", "17 --apply abc", "17 --dry-run --apply " + headSHA, "17 18", "17 -R ../repo", "0",
		"-R other/repo " + prURL, "https://other.example.org/org/repo/pull/17", "--base= 17", "-R org/repo", "--unknown",
	} {
		opts, err := parse(strings.Fields(args), io.Discard)
		if err == nil {
			_, err = resolve(nil, opts, "")
		}
		if err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func FuzzResolvePR(f *testing.F) {
	f.Add(prURL)
	f.Add("17")
	f.Add("https://github.com/../repo/pull/17")
	f.Fuzz(func(t *testing.T, input string) {
		if input == "" {
			return
		}
		result, err := resolve(nil, options{pr: input, repo: "org/repo"}, "")
		if err == nil && (result.number < 1 || !strings.EqualFold(result.repo, "org/repo") || result.host != "github.com") {
			t.Fatalf("unexpected %+v", result)
		}
	})
}

func pull(base, head string) string {
	return fmt.Sprintf(`{"number":17,"state":"open","draft":false,"merged":false,"mergeable_state":"clean",
 "base":{"ref":"main","repo":{"full_name":"org/repo"},"sha":%q},"head":{"sha":%q}}`, base, head)
}

func row(parent, sha string) string {
	return fmt.Sprintf(`{"sha":%q,"parents":[{"sha":%q}],"commit":{"verification":{"verified":true}}}`, sha, parent)
}

func page(rows ...string) string {
	return `{"ahead_by":2,"behind_by":0,"total_commits":2,"status":"ahead","commits":[` + strings.Join(rows, ",") + `]}`
}

type fixture struct {
	pr, second, firstPage, nextPage, response string
	reads                                     int
	updates                                   []string
}

func example(base, mid, head string) *fixture {
	return &fixture{
		pr: pull(base, head), second: pull(base, head), firstPage: page(row(base, mid)), nextPage: page(row(mid, head)),
		response: `{"ref":"refs/heads/main","object":{"sha":"` + head + `"}}`,
	}
}

func (f *fixture) run(dst any, args ...string) error {
	path := strings.Join(args, " ")
	switch {
	case path == "api --hostname github.com repos/org/repo/pulls/17":
		f.reads++
		if f.reads == 1 {
			return json.Unmarshal([]byte(f.pr), dst)
		}

		return json.Unmarshal([]byte(f.second), dst)
	case strings.HasSuffix(path, "?per_page=100&page=1"):
		return json.Unmarshal([]byte(f.firstPage), dst)
	case strings.HasSuffix(path, "?per_page=100&page=2"):
		return json.Unmarshal([]byte(f.nextPage), dst)
	case strings.Contains(path, "--method PATCH"):
		f.updates = append(f.updates, path)
		if f.response == "" {
			return io.ErrUnexpectedEOF
		}

		return json.Unmarshal([]byte(f.response), dst)
	default:
		return fmt.Errorf("%w: unexpected call %s", errInput, path)
	}
}

func (f *fixture) client() client { return client{target{"github.com", "org/repo", 17}, f.run} }

func TestPreviewAndApply(t *testing.T) {
	f := example(baseSHA, midSHA, headSHA)
	var out bytes.Buffer
	if err := f.client().merge(options{base: "main"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--apply "+headSHA) || len(f.updates) != 0 || f.reads != 1 {
		t.Fatalf("preview %s", out.String())
	}
	branch := "release/v1#beta"
	f.pr = strings.ReplaceAll(f.pr, "main", branch)
	f.second = f.pr
	f.response = strings.ReplaceAll(f.response, "main", branch)
	if err := f.client().merge(options{base: branch, apply: headSHA}, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := "api --hostname github.com repos/org/repo/git/refs/heads/release/v1%23beta --method PATCH -f sha=" + headSHA + " -F force=false"
	if f.reads != 3 || len(f.updates) != 1 || f.updates[0] != want {
		t.Fatalf("unexpected calls %+v", f)
	}
}

func TestRefusals(t *testing.T) {
	for _, tc := range []struct{ field, old, replacement string }{
		{"pr", "open", "closed"},
		{"pr", "clean", "blocked"},
		{"pr", "clean", "unknown"},
		{"pr", "main", "develop"},
		{"pr", "org/repo", "other/repo"},
		{"pr", "false", "true"},
		{"pr", headSHA, midSHA},
		{"pr", `"draft":false,`, ""},
		{"second", headSHA, midSHA},
		{"second", baseSHA, midSHA},
		{"second", "clean", "unstable"},
		{"second", "open", "closed"},
		{"first", "ahead\"", "diverged\""},
		{"first", "ahead\"", "behind\""},
		{"first", "ahead\"", "identical\""},
		{"first", "true", "false"},
		{"next", "true", "false"},
		{"next", midSHA, baseSHA},
		{"next", headSHA, midSHA},
		{"next", row(midSHA, headSHA), ""},
		{"next", `"total_commits":2`, `"total_commits":3`},
		{"first", `"parents":[`, `"parents":[{"sha":"other"},`},
	} {
		t.Run(tc.field+"-"+tc.replacement, func(t *testing.T) {
			f := example(baseSHA, midSHA, headSHA)
			field := map[string]*string{"pr": &f.pr, "second": &f.second, "first": &f.firstPage, "next": &f.nextPage}[tc.field]
			*field = strings.ReplaceAll(*field, tc.old, tc.replacement)
			err := f.client().merge(options{base: "main", apply: headSHA}, io.Discard)
			if !errors.Is(err, errRefused) || len(f.updates) != 0 {
				t.Fatalf("expected refusal without PATCH, got %v %v", err, f.updates)
			}
		})
	}
}

func TestNoRetry(t *testing.T) {
	for _, response := range []string{"", "{}", "malformed"} {
		f := example(baseSHA, midSHA, headSHA)
		f.response = response
		err := f.client().merge(options{base: "main", apply: headSHA}, io.Discard)
		if err == nil || len(f.updates) != 1 {
			t.Fatalf("err %v, calls %v", err, f.updates)
		}
	}
}
