package main

import (
	"os"
	"os/exec"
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
	same := pullRequest{HeadRefName: needed[0].branch(), Body: "Security-Fix: patch\nEcosystem: Go module\nPackage: golang.org/x/net\n"}
	if item, ok := neededFor(same, needed); !ok || item.name != "golang.org/x/net" {
		t.Fatalf("same target: %+v %v", item, ok)
	}
	older := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0"))}
	if _, ok := neededFor(older, needed); ok {
		t.Fatal("a fix replaced by a newer target is still needed")
	}
}

func TestResolvedCoversAndReplacement(t *testing.T) {
	body := "Security-Fix: patch\r\nAdvisories: 1\r\nEcosystem: Go module\r\nPackage: golang.org/x/net\r\nAdvisory: GO-2026-0001\r\nDirectory: .\r\nDirectory: hack/tool\r\n\r\n## Summary\nAdvisory: GO-2026-9999\n"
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

	goBody := strings.Replace(body, "Ecosystem: Go module\r\nPackage: golang.org/x/net", "Ecosystem: Go\r\nPackage: go", 1)
	goPR := pullRequest{HeadRefName: branchName("stdlib", "stdlib", mustVersion(t, "1.26.13")), Body: goBody}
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
	got := replacementsFirst(bumps, map[string][]pullRequest{bumps[2].key(): {{Number: 1}}})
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
	return fakeTools(t, "gh", "git")
}

// fakeTools puts the named commands on PATH, logging their arguments. gh
// fails to close a pull request and reports the mergeable state in
// FAKE_STATE, clean by default.
func fakeTools(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >> \"$FAKE_LOG\"\n" +
		"case \"$(basename \"$0\") $*\" in\n" +
		"  'gh pr close'*) exit 1 ;;\n" +
		"  'gh api'*) echo \"{\\\"mergeable_state\\\":\\\"${FAKE_STATE:-clean}\\\"}\" ;;\n" +
		"esac\n"
	for _, name := range names {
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
			Body: "Security-Fix: patch\nEcosystem: Go module\nPackage: golang.org/x/net\nAdvisory: GO-2026-0001\nDirectory: .\n"},
		{Number: 2, HeadRefName: branchName("go", "golang.org/x/text", mustVersion(t, "0.30.0")), HeadSHA: strings.Repeat("b", 40),
			Body: "Security-Fix: patch\nAdvisory: GO-2026-0002\nImage: hack/tool v1.0.0\n"},
	}
	return prs, needed
}

func TestRefreshDryRunChangesNothing(t *testing.T) {
	log := fakeCommands(t)
	prs, needed := refreshFixture(t)
	claimed := 0
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, false, map[string]version{}, func(bump) { claimed++ })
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
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, true, map[string]version{}, func(bump) { claimed++ })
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

func TestRefreshClosesAResolvedFixBeforeMatchingIt(t *testing.T) {
	fakeCommands(t)
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "1.0.1"), directories: []string{"hack/other"}, vulnIDs: []string{"GO-2026-0002"}}}
	prs := []pullRequest{{Number: 1, HeadRefName: needed[0].branch(), Body: "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: .\n"}}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0002": true}, false, map[string]version{}, func(bump) {})
	if len(result.closed) != 1 {
		t.Fatalf("closed = %+v", result.closed)
	}
}

func TestRefreshLeavesReplacedFixesOpenUntilTheReplacementOpens(t *testing.T) {
	log := fakeCommands(t)
	body := "Security-Fix: patch\nEcosystem: Go module\nPackage: golang.org/x/net\nAdvisory: GO-2026-0001\nDirectory: .\nImage: hack/tool v1.0.0\n"
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "1.0.2"), directories: []string{"."}, vulnIDs: []string{"GO-2026-0001"}, images: []string{"hack/tool"}}}
	prs := []pullRequest{
		{Number: 1, HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "1.0.0")), Body: body},
		{Number: 2, HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "1.0.1")), Body: body},
	}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, true, map[string]version{}, func(bump) {})
	if len(result.closed) != 0 || result.failures != 0 {
		t.Fatalf("closed = %+v, failures = %d", result.closed, result.failures)
	}
	if got := result.predecessors[needed[0].key()]; len(got) != 2 {
		t.Fatalf("predecessors = %+v", result.predecessors)
	}
	if calls, err := os.ReadFile(log); err == nil && strings.Contains(string(calls), "pr close") {
		t.Fatalf("closed before the replacement opened:\n%s", calls)
	}
}

func TestRefreshClosesAFixAnOpenReplacementCovers(t *testing.T) {
	fakeCommands(t)
	old := "Security-Fix: patch\nEcosystem: Go module\nPackage: golang.org/x/net\nAdvisory: GO-2026-0001\nDirectory: .\nDirectory: hack/tool\n"
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "1.0.1"), directories: []string{".", "hack/tool"}, vulnIDs: []string{"GO-2026-0001"}}}
	predecessor := pullRequest{Number: 1, HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "1.0.0")), Body: old}
	open := map[string]bool{"GO-2026-0001": true}

	full := pullRequest{Number: 2, HeadRefName: needed[0].branch(), Body: old}
	prs := []pullRequest{predecessor, full}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, open, false, map[string]version{}, func(bump) {})
	if len(result.closed) != 1 || result.closed[0].Number != 1 {
		t.Fatalf("closed = %+v", result.closed)
	}

	partial := pullRequest{Number: 2, HeadRefName: needed[0].branch(), Body: "Security-Fix: patch\nAdvisory: GO-2026-0001\nDirectory: hack/tool\n"}
	prs = []pullRequest{predecessor, partial}
	result = refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, needed, open, false, map[string]version{}, func(bump) {})
	if len(result.closed) != 0 || len(result.predecessors) != 0 {
		t.Fatalf("a partial replacement closed or replaces it: %+v %+v", result.closed, result.predecessors)
	}
}

func TestReservedConflict(t *testing.T) {
	replacement := bump{ecosystem: "go", name: "a", target: mustVersion(t, "1.0.1"), images: []string{"hack/tool"}}
	other := bump{ecosystem: "go", name: "b", target: mustVersion(t, "1.0.1"), images: []string{"hack/tool"}}
	reservedFor := map[string]string{"hack/tool": replacement.key()}
	if got := reservedConflict(replacement, reservedFor); got != "" {
		t.Fatalf("the replacement conflicts with its own reservation: %s", got)
	}
	if got := reservedConflict(other, reservedFor); got != "hack/tool" {
		t.Fatalf("another fix can take a reserved tag: %q", got)
	}
	plan, _ := takeImagePlan([]bump{other, replacement}, 5, reservedFor)
	if len(plan) != 1 || plan[0].name != "a" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestRefreshKeepsTheBranchWhenTheLeaseIsRejected(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	log := fakeTools(t, "gh")
	t.Setenv("FAKE_STATE", "dirty")
	remote := filepath.Join(t.TempDir(), "remote.git")
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %s", strings.Join(args, " "), out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("", "init", "--bare", "--initial-branch=main", remote)
	git(root, "init", "--initial-branch=main")
	git(root, "remote", "add", "origin", remote)
	write("Dockerfile", "FROM golang:1.26.12-alpine\n")
	git(root, "add", "Dockerfile")
	git(root, "commit", "-m", "init")
	git(root, "push", "--set-upstream", "origin", "main")
	stale := git(root, "rev-parse", "HEAD")

	// Someone pushes to the fix branch after the pull request was read.
	branch := branchName("stdlib", "stdlib", mustVersion(t, "1.26.13"))
	git(root, "checkout", "-b", branch)
	write("NOTES", "a commit the bot must not lose\n")
	git(root, "add", "NOTES")
	git(root, "commit", "-m", "someone else's commit")
	git(root, "push", "origin", branch)
	theirs := git(root, "rev-parse", "HEAD")
	git(root, "checkout", "main")

	needed := []bump{{ecosystem: "stdlib", name: "stdlib", current: mustVersion(t, "1.26.12"), target: mustVersion(t, "1.26.13"), directories: []string{"."}, vulnIDs: []string{"GO-2026-0001"}}}
	prs := []pullRequest{{Number: 1, HeadRefName: branch, HeadSHA: stale, Body: "Security-Fix: patch\nEcosystem: Go\nPackage: go\nAdvisory: GO-2026-0001\nDirectory: .\n"}}
	claimed := 0
	result := refreshOwn(root, "o/r", commitAuthor{name: "bot", email: "bot@example.com"}, prs, prs, needed, map[string]bool{"GO-2026-0001": true}, true, map[string]version{}, func(bump) { claimed++ })
	if result.failures != 1 || len(result.closed) != 0 || claimed != 0 {
		t.Fatalf("failures %d, closed %+v, claimed %d", result.failures, result.closed, claimed)
	}
	if got := strings.Fields(git(root, "ls-remote", "origin", "refs/heads/"+branch)); len(got) == 0 || got[0] != theirs {
		t.Fatalf("the branch moved: %v, want %s", got, theirs)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calls), "gh pr close") || strings.Contains(string(calls), "gh pr edit") {
		t.Fatalf("the pull request was changed:\n%s", calls)
	}
}

func TestPackagesWithTheSameBranchSlug(t *testing.T) {
	open := map[string]bool{"GHSA-1": true}
	scoped := bump{ecosystem: "yarn", name: "@babel/core", target: mustVersion(t, "7.0.1"), directories: []string{"."}, vulnIDs: []string{"GHSA-1"}}
	header := "Security-Fix: patch\nEcosystem: npm\nPackage: babel-core\nAdvisory: GHSA-1\nDirectory: .\n"
	if branchName("yarn", "babel-core", scoped.target) != scoped.branch() {
		t.Fatal("the slugs no longer collide; this test is moot")
	}
	sameBranch := pullRequest{HeadRefName: scoped.branch(), Body: header}
	if _, ok := neededFor(sameBranch, []bump{scoped}); ok {
		t.Fatal("babel-core matches the plan for @babel/core")
	}
	older := pullRequest{HeadRefName: branchName("yarn", "babel-core", mustVersion(t, "7.0.0")), Body: header}
	if _, ok := replacement(older, []bump{scoped}, open); ok {
		t.Fatal("@babel/core replaces babel-core")
	}
	scopedPR := pullRequest{HeadRefName: older.HeadRefName, Body: strings.Replace(header, "Package: babel-core", "Package: @babel/core", 1)}
	if _, ok := replacement(scopedPR, []bump{scoped}, open); !ok {
		t.Fatal("a newer @babel/core does not replace @babel/core")
	}
}

func TestRefreshTellsApartPackagesWithTheSameBranch(t *testing.T) {
	fakeCommands(t)
	open := map[string]bool{"GHSA-1": true}
	plan := func(name string) bump {
		return bump{ecosystem: "yarn", name: name, target: mustVersion(t, "7.0.1"), directories: []string{"."}, vulnIDs: []string{"GHSA-1"}}
	}
	header := func(name string) string {
		return "Security-Fix: patch\nEcosystem: npm\nPackage: " + name + "\nAdvisory: GHSA-1\nDirectory: .\n"
	}
	predecessor := pullRequest{Number: 1, HeadRefName: branchName("yarn", "babel-core", mustVersion(t, "7.0.0")), Body: header("babel-core")}

	// Both packages are planned to the same version: only babel-core's plan
	// gets the predecessor.
	prs := []pullRequest{predecessor}
	result := refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, []bump{plan("@babel/core"), plan("babel-core")}, open, false, map[string]version{}, func(bump) {})
	if len(result.predecessors) != 1 || len(result.predecessors[plan("babel-core").key()]) != 1 {
		t.Fatalf("predecessors = %+v", result.predecessors)
	}

	// The open pull request on the shared branch is for @babel/core, so it
	// does not replace babel-core.
	scoped := pullRequest{Number: 2, HeadRefName: plan("babel-core").branch(), Body: header("@babel/core")}
	prs = []pullRequest{predecessor, scoped}
	result = refreshOwn(t.TempDir(), "o/r", commitAuthor{}, prs, prs, []bump{plan("babel-core")}, open, false, map[string]version{}, func(bump) {})
	if len(result.closed) != 0 {
		t.Fatalf("closed for another package's pull request: %+v", result.closed)
	}
}

func openAlert(tool, id, path string) codeAlert {
	var alert codeAlert
	alert.Tool.Name = tool
	alert.Rule.ID = id
	alert.MostRecentInstance.Location.Path = path
	return alert
}

func TestOpenAlertsTheBotCanClose(t *testing.T) {
	tests := []struct {
		desc   string
		alerts []codeAlert
		want   []string
	}{
		{"go.mod", []codeAlert{openAlert("Trivy", "CVE-1", "go.mod")}, []string{"CVE-1"}},
		{"nested go.mod", []codeAlert{openAlert("Trivy", "CVE-1", "tools/x/go.mod")}, []string{"CVE-1"}},
		{"yarn lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "ui/yarn.lock")}, []string{"CVE-1"}},
		{"pnpm lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "pnpm-lock.yaml")}, []string{"CVE-1"}},
		{"npm lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "examples/app/package-lock.json")}, nil},
		{"file that only ends like a pnpm lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "old-pnpm-lock.yaml")}, nil},
		{"lower case tool name", []codeAlert{openAlert("trivy", "CVE-1", "Gemfile.lock")}, nil},
		{"govulncheck anywhere", []codeAlert{openAlert("govulncheck", "GO-2026-0001", "pkg/a/b.go")}, []string{"GO-2026-0001"}},
		{"another tool", []codeAlert{openAlert("CodeQL", "go/x", "pkg/a/b.go")}, []string{"go/x"}},
		{"no id", []codeAlert{openAlert("Trivy", "", "go.mod")}, nil},
		{
			"same advisory in both lockfiles",
			[]codeAlert{openAlert("Trivy", "CVE-1", "examples/app/package-lock.json"), openAlert("Trivy", "CVE-1", "pnpm-lock.yaml")},
			[]string{"CVE-1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			got := sortedKeys(openAlertIDs(tt.alerts))
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// A fix is resolved once its advisories are open only for a lockfile the bot
// does not update: the base branch already has the fix.
func TestFixIsResolvedWhenOnlyAnotherLockfileStillHasTheAdvisory(t *testing.T) {
	pr := pullRequest{Body: "Security-Fix: patch\nAdvisory: CVE-1\nAdvisory: CVE-2\nDirectory: .\n"}
	tests := []struct {
		desc   string
		alerts []codeAlert
		want   bool
	}{
		{"only the npm lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "examples/app/package-lock.json"), openAlert("Trivy", "CVE-2", "examples/app/package-lock.json")}, true},
		{"one advisory still in the pnpm lockfile", []codeAlert{openAlert("Trivy", "CVE-1", "examples/app/package-lock.json"), openAlert("Trivy", "CVE-2", "pnpm-lock.yaml")}, false},
		{"no alerts", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			if got := resolved(pr, openAlertIDs(tt.alerts)); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
