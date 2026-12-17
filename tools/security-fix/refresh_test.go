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

func TestResolvedCoversAndReplacement(t *testing.T) {
	body := "Security-Fix: patch\r\nAdvisories: 1\r\nAdvisory: GO-2026-0001\r\nDirectory: .\r\nDirectory: hack/tool\r\n\r\n## Summary\nAdvisory: GO-2026-9999\n"
	pr := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0")), Body: body}
	open := map[string]bool{"GO-2026-0001": true}
	if ids := headerValues(body, "Advisory"); len(ids) != 1 || ids[0] != "GO-2026-0001" {
		t.Fatalf("headerValues = %v", ids)
	}
	if resolved(pr, open) {
		t.Fatal("a fix whose advisory is still open is resolved")
	}
	if !resolved(pr, map[string]bool{"GO-2026-9999": true}) {
		t.Fatal("a fix whose advisories are all closed is not resolved")
	}
	if resolved(pullRequest{HeadRefName: pr.HeadRefName}, nil) {
		t.Fatal("a fix without advisories is resolved")
	}

	all := []string{".", "hack/tool"}
	plan := func(target string, directories, ids []string) bump {
		return bump{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, target), directories: directories, vulnIDs: ids}
	}
	if !covers(plan("0.39.0", all, []string{"GO-2026-0001"}), pr, open) {
		t.Fatal("the same plan does not cover it")
	}
	if covers(plan("0.39.0", []string{"hack/tool"}, []string{"GO-2026-0001"}), pr, open) {
		t.Fatal("a plan missing a directory covers it")
	}
	if !covers(plan("0.39.0", all, nil), pr, map[string]bool{}) {
		t.Fatal("a plan missing only a closed advisory does not cover it")
	}

	replaces := func(item bump) bool {
		_, ok := replacement(pr, []bump{item}, open)
		return ok
	}
	if !replaces(plan("0.40.0", all, []string{"GO-2026-0001", "GO-2026-0002"})) {
		t.Fatal("a newer fix that covers it does not replace it")
	}
	if replaces(plan("0.40.0", []string{"hack/tool"}, []string{"GO-2026-0001"})) {
		t.Fatal("a newer fix missing a directory replaces it")
	}
	if replaces(plan("0.40.0", all, []string{"GO-2026-0002"})) {
		t.Fatal("a newer fix missing an open advisory replaces it")
	}
	if replaces(plan("0.38.0", all, []string{"GO-2026-0001"})) {
		t.Fatal("a fix to an older version replaces it")
	}
	extra := pullRequest{HeadRefName: branchName("go", "golang.org/x/net-extra-tools", mustVersion(t, "0.39.0")), Body: body}
	other := bump{ecosystem: "go", name: "golang.org/x/net-extra", target: mustVersion(t, "0.40.0"), directories: all, vulnIDs: []string{"GO-2026-0001"}}
	if _, ok := replacement(extra, []bump{other}, open); ok {
		t.Fatal("a package whose name starts with another package's is replaced")
	}

	goPR := pullRequest{HeadRefName: branchName("stdlib", "stdlib", mustVersion(t, "1.26.13")), Body: body}
	goPlan := func(target string) bump {
		return bump{ecosystem: "stdlib", name: "stdlib", target: mustVersion(t, target), directories: all, vulnIDs: []string{"GO-2026-0001"}}
	}
	if _, ok := replacement(goPR, []bump{goPlan("1.26.14")}, open); !ok {
		t.Fatal("a newer Go patch on the same line does not replace it")
	}
	if _, ok := replacement(goPR, []bump{goPlan("1.27.5")}, open); ok {
		t.Fatal("a newer Go release line replaces it")
	}
}

func TestReplacementsFirst(t *testing.T) {
	bumps := []bump{
		{ecosystem: "go", name: "a", target: mustVersion(t, "1.0.0")},
		{ecosystem: "go", name: "b", target: mustVersion(t, "1.0.0")},
		{ecosystem: "go", name: "c", target: mustVersion(t, "1.0.0")},
	}
	got := replacementsFirst(bumps, map[string]bool{bumps[2].branch(): true})
	if got[0].name != "c" || got[1].name != "a" || got[2].name != "b" {
		t.Fatalf("order = %s %s %s", got[0].name, got[1].name, got[2].name)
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
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "0.40.0"), directories: []string{"."}, vulnIDs: []string{"GO-2026-0001"}}}
	prs := []pullRequest{
		{Number: 1, HeadRefName: needed[0].branch(), HeadSHA: strings.Repeat("a", 40),
			Body: "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: .\n"},
		{Number: 2, HeadRefName: branchName("go", "golang.org/x/text", mustVersion(t, "0.30.0")), HeadSHA: strings.Repeat("b", 40),
			Body: "Security-Fix: patch\nAdvisory: GO-2026-0002\nImage: hack/tool v1.0.0\n"},
	}
	return prs, needed
}

func TestRefreshDryRunChangesNothing(t *testing.T) {
	log := fakeCommands(t)
	prs, needed := refreshFixture(t)
	claimed := 0
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, false, 5, map[string]version{}, func(bump) { claimed++ })
	failures, closed := result.failures, result.closed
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
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, true, 5, map[string]version{}, func(bump) { claimed++ })
	failures, closed := result.failures, result.closed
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

func TestRefreshClosesForReplacementsWithinTheRunLimit(t *testing.T) {
	fakeCommands(t)
	body := "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: .\n"
	var needed []bump
	var prs []pullRequest
	for i, name := range []string{"golang.org/x/net", "golang.org/x/text"} {
		needed = append(needed, bump{ecosystem: "go", name: name, target: mustVersion(t, "1.0.1"), directories: []string{"."}, vulnIDs: []string{"GO-2026-0001"}})
		prs = append(prs, pullRequest{Number: i + 1, HeadRefName: branchName("go", name, mustVersion(t, "1.0.0")), Body: body})
	}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, false, 1, map[string]version{}, func(bump) {})
	if len(result.closed) != 1 || result.closed[0].Number != 1 {
		t.Fatalf("closed = %+v", result.closed)
	}
	if len(result.replacements) != 1 || !result.replacements[needed[0].branch()] {
		t.Fatalf("replacements = %v", result.replacements)
	}
}

func TestRefreshClosesAResolvedFixBeforeMatchingIt(t *testing.T) {
	fakeCommands(t)
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "1.0.1"), directories: []string{"hack/other"}, vulnIDs: []string{"GO-2026-0002"}}}
	prs := []pullRequest{{Number: 1, HeadRefName: needed[0].branch(), Body: "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: .\n"}}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0002": true}, false, 5, map[string]version{}, func(bump) {})
	if len(result.closed) != 1 {
		t.Fatalf("closed = %+v", result.closed)
	}
}

func TestRefreshReplacementSharedByTwoFixes(t *testing.T) {
	fakeCommands(t)
	body := "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: .\nImage: hack/tool v1.0.0\n"
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "1.0.2"), directories: []string{"."}, vulnIDs: []string{"GO-2026-0001"}, images: []string{"hack/tool"}}}
	prs := []pullRequest{
		{Number: 1, HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "1.0.0")), Body: body},
		{Number: 2, HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "1.0.1")), Body: body},
	}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, false, 1, map[string]version{}, func(bump) {})
	if len(result.closed) != 2 || len(result.replacements) != 1 {
		t.Fatalf("closed = %+v, replacements = %v", result.closed, result.replacements)
	}
}

func TestRefreshKeepsAFixWhoseReplacementCannotOpen(t *testing.T) {
	fakeCommands(t)
	fix := func(name string) string {
		return "Security-Fix: patch\nAdvisory: GO-" + name + "\nDirectory: .\nImage: hack/tool v1.0.0\n"
	}
	plan := func(name string) bump {
		return bump{ecosystem: "go", name: name, target: mustVersion(t, "1.0.1"), directories: []string{"."}, vulnIDs: []string{"GO-" + name}, images: []string{"hack/tool"}}
	}
	open := map[string]bool{"GO-a": true, "GO-b": true}
	pr := func(number int, name string) pullRequest {
		return pullRequest{Number: number, HeadRefName: branchName("go", name, mustVersion(t, "1.0.0")), Body: fix(name)}
	}

	// Another open pull request holds the image tag.
	holder := pullRequest{Number: 9, HeadRefName: "dependabot/x", Body: "Image: hack/tool v1.0.0\n"}
	prs := []pullRequest{pr(1, "a"), holder}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs[:1], []bump{plan("a")}, open, false, 5, map[string]version{}, func(bump) {})
	if len(result.closed) != 0 {
		t.Fatalf("closed with the tag held: %+v", result.closed)
	}

	// Two replacements move the same image tag: only the first goes ahead.
	// The second fix does not hold the tag yet; its replacement needs it.
	second := pr(2, "b")
	second.Body = strings.Replace(second.Body, "Image: hack/tool v1.0.0\n", "", 1)
	prs = []pullRequest{pr(1, "a"), second}
	result = refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, []bump{plan("a"), plan("b")}, open, false, 5, map[string]version{}, func(bump) {})
	if len(result.closed) != 1 || result.closed[0].Number != 1 {
		t.Fatalf("closed with competing replacements: %+v", result.closed)
	}
}
