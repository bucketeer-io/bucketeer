package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnFixes(t *testing.T) {
	prs := []pullRequest{
		{Number: 1, Author: "bot[bot]", Body: "Security-Fix: yes", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "main"},
		{Number: 2, Author: "dependabot[bot]", Body: "Bumps x", HeadRefName: "dependabot/go_modules/x-1.0.0"},
		{Number: 3, Author: "bot[bot]", Body: "Release 1.0.0", HeadRefName: "release-please--branches--main"},
		{Number: 4, Author: "someone", Body: "Security-Fix: copied", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "main"},
		{Number: 5, Author: "bot[bot]", Body: "Security-Fix: yes", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "release-1.0"},
	}
	if got := onBase(prs, "main"); len(got) != 2 || got[0].Number != 1 || got[1].Number != 4 {
		t.Fatalf("onBase = %+v", got)
	}
	own := ownFixes(onBase(prs, "main"), "bot[bot]")
	if len(own) != 1 || own[0].Number != 1 {
		t.Fatalf("own = %+v", own)
	}
	if got := ownFixes(prs, ""); got != nil {
		t.Fatalf("no bot name: %+v", got)
	}
	others := withoutPRs(prs, own)
	if len(others) != 4 || others[0].Number != 2 {
		t.Fatalf("others = %+v", others)
	}
}

func TestNeededFor(t *testing.T) {
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "0.40.0")}}
	same := pullRequest{HeadRefName: needed[0].branch()}
	if item, ok := neededFor(same, needed); !ok || item.name != "golang.org/x/net" {
		t.Fatalf("same target: %+v %v", item, ok)
	}
	older := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0"))}
	if _, ok := neededFor(older, needed); ok {
		t.Fatal("a fix replaced by a newer target is still needed")
	}
}

func TestObsolete(t *testing.T) {
	body := "Security-Fix: patch\r\nAdvisories: 1\r\nAdvisory: GO-2026-0001\r\nDirectory: .\r\nDirectory: hack/tool\r\n\r\n## Summary\nAdvisory: GO-2026-9999\n"
	pr := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0")), Body: body}
	open := map[string]bool{"GO-2026-0001": true}
	if ids := headerValues(body, "Advisory"); len(ids) != 1 || ids[0] != "GO-2026-0001" {
		t.Fatalf("headerValues = %v", ids)
	}
	if obsolete(pr, nil, open) {
		t.Fatal("a fix whose advisory is still open is obsolete")
	}
	if !obsolete(pr, nil, map[string]bool{"GO-2026-9999": true}) {
		t.Fatal("a fix whose advisories are all closed is not obsolete")
	}
	if obsolete(pullRequest{HeadRefName: pr.HeadRefName}, nil, nil) {
		t.Fatal("a fix without advisories is obsolete")
	}

	planned := func(target string, directories, ids []string) []bump {
		return []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, target), directories: directories, vulnIDs: ids}}
	}
	all := []string{".", "hack/tool"}
	if !obsolete(pr, planned("0.40.0", all, []string{"GO-2026-0001", "GO-2026-0002"}), open) {
		t.Fatal("a fix a newer one fully covers is not obsolete")
	}
	if obsolete(pr, planned("0.40.0", []string{"hack/tool"}, []string{"GO-2026-0001"}), open) {
		t.Fatal("a newer fix missing a directory replaces it")
	}
	if obsolete(pr, planned("0.40.0", all, []string{"GO-2026-0002"}), open) {
		t.Fatal("a newer fix missing an advisory replaces it")
	}
	if obsolete(pr, planned("0.38.0", all, []string{"GO-2026-0001"}), open) {
		t.Fatal("a fix to an older version replaces it")
	}
	other := []bump{{ecosystem: "go", name: "golang.org/x/net-extra", target: mustVersion(t, "0.40.0"), directories: all, vulnIDs: []string{"GO-2026-0001"}}}
	extra := pullRequest{HeadRefName: branchName("go", "golang.org/x/net-extra-tools", mustVersion(t, "0.39.0")), Body: body}
	if obsolete(extra, other, open) {
		t.Fatal("a package whose name starts with another package's is replaced")
	}
}

func TestNeedsRebuild(t *testing.T) {
	for state, want := range map[string]bool{
		"dirty":    true,
		"behind":   true,
		"clean":    false,
		"blocked":  false,
		"unstable": false,
		"unknown":  false,
	} {
		if got := needsRebuild(state); got != want {
			t.Errorf("%s: got %v", state, got)
		}
	}
}

// fakeCommands puts gh and git on PATH that only log their arguments. gh
// fails to close a pull request and reports every pull request as clean.
func fakeCommands(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >> \"$FAKE_LOG\"\n" +
		"case \"$(basename \"$0\") $*\" in\n" +
		"  'gh pr close'*) exit 1 ;;\n" +
		"  'gh api'*) echo '{\"mergeable_state\":\"clean\"}' ;;\n" +
		"esac\n"
	for _, name := range []string{"gh", "git"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_LOG", log)
	return log
}

func refreshFixture(t *testing.T) ([]pullRequest, []bump) {
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "0.40.0")}}
	prs := []pullRequest{
		{Number: 1, HeadRefName: needed[0].branch(), HeadSHA: strings.Repeat("a", 40)},
		{Number: 2, HeadRefName: branchName("go", "golang.org/x/text", mustVersion(t, "0.30.0")), HeadSHA: strings.Repeat("b", 40),
			Body: "Security-Fix: patch\nAdvisory: GO-2026-0002\nImage: hack/tool v1.0.0\n"},
	}
	return prs, needed
}

func TestRefreshDryRunChangesNothing(t *testing.T) {
	log := fakeCommands(t)
	prs, needed := refreshFixture(t)
	claimed := 0
	failures, closed := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, nil, false, map[string]version{}, func(bump) { claimed++ })
	if failures != 0 || len(closed) != 1 || closed[0].Number != 2 {
		t.Fatalf("failures %d, closed %+v", failures, closed)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		calls, _ := os.ReadFile(log)
		t.Fatalf("a dry run ran commands:\n%s", calls)
	}
}

func TestRefreshKeepsAFixItFailedToClose(t *testing.T) {
	log := fakeCommands(t)
	prs, needed := refreshFixture(t)
	claimed := 0
	failures, closed := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, nil, true, map[string]version{}, func(bump) { claimed++ })
	if failures != 1 || len(closed) != 0 {
		t.Fatalf("failures %d, closed %+v", failures, closed)
	}
	if claimed != 1 {
		t.Fatalf("the clean fix was claimed %d times", claimed)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "gh pr close 2 ") || strings.Contains(string(calls), "git ") {
		t.Fatalf("unexpected commands:\n%s", calls)
	}
}
