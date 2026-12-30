package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustVersion(t *testing.T, text string) version {
	t.Helper()
	parsed, ok := parseVersion(text)
	if !ok {
		t.Fatalf("parse %s", text)
	}
	return parsed
}

func TestChooseTarget(t *testing.T) {
	cases := []struct {
		current   string
		fixes     []string
		toolchain bool
		want      string
		action    string
		ok        bool
	}{
		{"1.20.1", []string{"1.20.2"}, false, "1.20.2", "patch", true},
		{"1.85.0", []string{"1.86.0"}, false, "1.86.0", "minor", true},
		{"1.9.0", []string{"2.0.0"}, false, "", "", false},
		{"0.35.0", []string{"0.35.1"}, false, "0.35.1", "patch", true},
		{"0.62.0", []string{"0.64.0"}, false, "0.64.0", "minor", true},
		{"0.35.0", []string{"0.311.3"}, false, "", "", false},
		{"1.26.11", []string{"1.26.12", "1.27.5"}, true, "1.26.12", "patch", true},
		{"1.26.12", []string{"1.27.0"}, true, "", "", false},
		{"1.20.2", []string{"1.20.2"}, false, "", "", false},
	}
	for _, tc := range cases {
		fixes := make([]version, 0, len(tc.fixes))
		for _, fix := range tc.fixes {
			fixes = append(fixes, mustVersion(t, fix))
		}
		got, action, ok := chooseTarget(mustVersion(t, tc.current), fixes, tc.toolchain)
		if ok != tc.ok || (ok && (got.String() != tc.want || action != tc.action)) {
			t.Errorf("%s toolchain=%v: got %s %s %v, want %s %s %v", tc.current, tc.toolchain, got, action, ok, tc.want, tc.action, tc.ok)
		}
	}
	if _, ok := parseVersion("v0.0.0-20250319"); ok {
		t.Fatal("pseudo-version parsed")
	}
}

func TestGroupBumps(t *testing.T) {
	raws := []raw{
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.2"), "patch", ".", "CVE-1", nil},
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.2"), "patch", "hack/create-e2e-accounts", "GO-1", nil},
	}
	bumps, skipped := groupBumps(raws, nil)
	if len(skipped) != 0 || len(bumps) != 1 {
		t.Fatalf("bumps=%d skipped=%v", len(bumps), skipped)
	}
	if bumps[0].action != "patch" || strings.Join(bumps[0].vulnIDs, ",") != "CVE-1,GO-1" {
		t.Fatalf("%+v", bumps[0])
	}
	if !strings.Contains(bumps[0].body(), markerPatch) || !strings.Contains(bumps[0].body(), "Advisories: 2") {
		t.Fatal(bumps[0].body())
	}
	header, _, _ := strings.Cut(bumps[0].body(), "\n\n")
	for _, line := range []string{
		"Ecosystem: Go module", "Package: github.com/klauspost/compress", "From: 1.20.1", "To: 1.20.2",
		"Advisory: CVE-1", "Advisory: GO-1", "Directory: .", "Directory: hack/create-e2e-accounts",
	} {
		if !strings.Contains(header+"\n", line+"\n") {
			t.Fatalf("missing %q in\n%s", line, header)
		}
	}
	// The header lines must not make the pull request look like it covers a
	// version it does not bump.
	if requestsBump("unrelated", bumps[0].body(), "github.com/klauspost/compress", mustVersion(t, "1.20.1")) {
		t.Fatal("the From line counted as a destination")
	}

	bumps, skipped = groupBumps(raws[:1], []pullRequest{{Title: "build(deps): bump github.com/klauspost/compress from 1.20.1 to 1.20.2"}})
	if len(bumps) != 0 || len(skipped) != 1 {
		t.Fatalf("existing pr: bumps=%d skipped=%v", len(bumps), skipped)
	}
	split := []raw{
		{"yarn", "js-yaml", mustVersion(t, "4.1.0"), mustVersion(t, "4.1.1"), "patch", "evaluation/typescript", "A", nil},
		{"yarn", "js-yaml", mustVersion(t, "4.1.0"), mustVersion(t, "4.1.1"), "patch", "ui/dashboard", "B", nil},
	}
	open := []pullRequest{{Title: "build(deps): bump js-yaml from 4.1.0 to 4.1.1 in /evaluation/typescript"}}
	bumps, _ = groupBumps(split, open)
	if len(bumps) != 1 || len(bumps[0].directories) != 1 || bumps[0].directories[0] != "ui/dashboard" {
		t.Fatalf("%+v", bumps)
	}

	minor := []raw{{"go", "google.golang.org/grpc", mustVersion(t, "1.85.0"), mustVersion(t, "1.86.0"), "minor", ".", "GO-9", nil}}
	bumps, _ = groupBumps(minor, nil)
	if bumps[0].action != "minor" || !strings.Contains(bumps[0].body(), markerMinor) || strings.Contains(bumps[0].body(), markerPatch) {
		t.Fatal(bumps[0].body())
	}
}

func TestTrivyMessageAndDevDependency(t *testing.T) {
	message := "Package: dompurify\nInstalled Version: 3.4.17\nVulnerability CVE-2026-144292\nSeverity: HIGH\nFixed Version: 3.5.0\n"
	pkg, installed, fixed, ok := parseTrivy(message)
	if !ok || pkg != "dompurify" || installed != "3.4.17" || fixed != "3.5.0" {
		t.Fatalf("%s %s %s %v", pkg, installed, fixed, ok)
	}
	if !directDevOnly(map[string]any{"devDependencies": map[string]any{"eslint": "9.0.0"}}, "eslint") {
		t.Fatal("eslint should be dev-only")
	}
	if directDevOnly(map[string]any{"dependencies": map[string]any{"js-yaml": "4.1.0"}}, "js-yaml") {
		t.Fatal("js-yaml is a runtime dependency")
	}
}

func TestGovulncheckPicksCalledModule(t *testing.T) {
	advisory := osvAdvisory{
		Aliases: []string{"CVE-2026-1"},
		Affected: []struct {
			Package struct {
				Name string `json:"name"`
			} `json:"package"`
			Ranges []struct {
				Events []map[string]string `json:"events"`
			} `json:"ranges"`
		}{
			{Package: struct {
				Name string `json:"name"`
			}{"stdlib"}, Ranges: []struct {
				Events []map[string]string `json:"events"`
			}{{Events: []map[string]string{{"fixed": "1.26.12"}, {"fixed": "1.27.5"}}}}},
			{Package: struct {
				Name string `json:"name"`
			}{"golang.org/x/net"}, Ranges: []struct {
				Events []map[string]string `json:"events"`
			}{{Events: []map[string]string{{"fixed": "0.64.0"}}}}},
		},
	}
	versions := map[string]map[string]version{
		"stdlib":           {".": mustVersion(t, "1.26.12")},
		"golang.org/x/net": {".": mustVersion(t, "0.62.0")},
	}
	message := "Your code calls vulnerable functions in 1 package (golang.org/x/net/http2)."
	raws, note := rawsFromGovulncheck(message, "go.mod", "GO-2026-7051", advisory, versions, nil)
	if note != "" || len(raws) != 1 || raws[0].name != "golang.org/x/net" || raws[0].action != "minor" {
		t.Fatalf("%v %s", raws, note)
	}

	// The same module in a hack tool was scanned on its own. A call found in
	// the root module does not upgrade it there.
	versions["golang.org/x/net"]["hack/create-e2e-accounts"] = mustVersion(t, "0.62.0")
	raws, _ = rawsFromGovulncheck(message, "go.mod", "GO-2026-7051", advisory, versions, nil)
	if len(raws) != 1 || raws[0].directory != "." {
		t.Fatalf("root alert: %v", raws)
	}
	raws, _ = rawsFromGovulncheck(message, "hack/create-e2e-accounts/go.mod", "GO-2026-7051", advisory, versions, nil)
	if len(raws) != 1 || raws[0].directory != "hack/create-e2e-accounts" {
		t.Fatalf("hack alert: %v", raws)
	}

	raws, note = rawsFromGovulncheck(message, "go.mod", "GO-2026-7051", advisory, versions, map[string]bool{"CVE-2026-1": true})
	if len(raws) != 0 || !strings.Contains(note, "accepted exception") {
		t.Fatalf("%v %s", raws, note)
	}

	// x/net can be fixed, Go cannot: the fix is opened and Go is reported.
	both := "Your code calls vulnerable functions in 2 packages (net/http, golang.org/x/net/http2)."
	versions["stdlib"]["."] = mustVersion(t, "1.25.9")
	raws, note = rawsFromGovulncheck(both, "go.mod", "GO-2026-7051", advisory, versions, nil)
	if len(raws) != 1 || raws[0].name != "golang.org/x/net" || note != attentionPrefix+"GO-2026-7051: stdlib: "+reasonGoMinor {
		t.Fatalf("%v %s", raws, note)
	}

	// A pseudo-version is not in versions; it is not "already fixed".
	delete(versions["golang.org/x/net"], ".")
	raws, note = rawsFromGovulncheck(message, "go.mod", "GO-2026-7051", advisory, versions, nil)
	if len(raws) != 0 || note != attentionPrefix+"GO-2026-7051: golang.org/x/net: "+reasonNoRelease {
		t.Fatalf("%v %s", raws, note)
	}
}

func TestGoFileEdits(t *testing.T) {
	goMod := "module example\n\ngo 1.26.11\n\nrequire golang.org/x/net v1.26.4\n"
	updated := updateGoMod(goMod, mustVersion(t, "1.26.12"))
	if !strings.Contains(updated, "go 1.26.12\n") || !strings.Contains(updated, "v1.26.4\n") {
		t.Fatal(updated)
	}
	image := "FROM golang:1.26.11\ncurl go1.26.11.linux-${ARCH}\nFROM node:22.18.0\n"
	rewritten := updateGoImages(image, mustVersion(t, "1.26.12"))
	if !strings.Contains(rewritten, "golang:1.26.12") || !strings.Contains(rewritten, "go1.26.12.linux") || !strings.Contains(rewritten, "node:22.18.0") {
		t.Fatal(rewritten)
	}
	if incrementTag("TAG=v0.0.11\n") != "TAG=v0.0.12\n" {
		t.Fatal(incrementTag("TAG=v0.0.11\n"))
	}
	if nextImageTag("TAG=v0.0.11\n", mustVersion(t, "0.0.12")) != "TAG=v0.0.13\n" {
		t.Fatal(nextImageTag("TAG=v0.0.11\n", mustVersion(t, "0.0.12")))
	}
}

func TestTrivyGoFinding(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n\ngo 1.26.12\n\nrequire github.com/klauspost/compress v1.20.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Package: github.com/klauspost/compress\nInstalled Version: v1.20.1\nFixed Version: 1.20.2\n"
	raws, note := rawsFromTrivy(message, "go.mod", "CVE-2026-116591", readGoMods(root), root, nil)
	if note != "" || len(raws) != 1 || raws[0].action != "patch" || raws[0].target.String() != "1.20.2" {
		t.Fatalf("%v %s", raws, note)
	}

	hack := filepath.Join(root, "hack", "tool")
	if err := os.MkdirAll(hack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hack, "go.mod"), []byte("module tool\n\ngo 1.26.12\n\nrequire github.com/klauspost/compress v1.20.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raws, _ = rawsFromTrivy(message, "hack/tool/go.mod", "CVE-2026-116591", readGoMods(root), root, nil)
	if len(raws) != 1 || raws[0].directory != "hack/tool" {
		t.Fatalf("only the alert's go.mod: %v", raws)
	}

	pseudo := "v1.20.2-0.20260101000000-abcdef123456"
	if err := os.WriteFile(filepath.Join(hack, "go.mod"), []byte("module tool\n\ngo 1.26.12\n\nrequire github.com/klauspost/compress "+pseudo+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	message = "Package: github.com/klauspost/compress\nInstalled Version: " + pseudo + "\nFixed Version: 1.20.2\n"
	raws, note = rawsFromTrivy(message, "hack/tool/go.mod", "CVE-2026-116591", readGoMods(root), root, nil)
	if len(raws) != 0 || note != attentionPrefix+"github.com/klauspost/compress "+pseudo+": "+reasonNoRelease {
		t.Fatalf("pseudo-version: %v %s", raws, note)
	}
}

func TestYarnDevDependencyIsSkipped(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "evaluation", "typescript")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]any{"devDependencies": map[string]string{"cross-spawn": "6.0.6"}})
	if err := os.WriteFile(filepath.Join(dir, "package.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "yarn.lock"), []byte("cross-spawn@6.0.6:\n  version \"6.0.6\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Package: cross-spawn\nInstalled Version: 6.0.6\nFixed Version: 6.0.10\n"
	raws, note := rawsFromTrivy(message, "evaluation/typescript/yarn.lock", "CVE-1", nil, root, nil)
	if len(raws) != 0 || !strings.Contains(note, "dev dependency") {
		t.Fatalf("%v %s", raws, note)
	}

	// A runtime package also depends on that copy. Trivy reports it for that
	// reason, so it is fixed.
	lock := "cross-spawn@6.0.6, cross-spawn@^6.0.0:\n  version \"6.0.6\"\n\nexeca@1.0.0:\n  version \"1.0.0\"\n  dependencies:\n    cross-spawn \"^6.0.0\"\n"
	if err := os.WriteFile(filepath.Join(dir, "yarn.lock"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	raws, note = rawsFromTrivy(message, "evaluation/typescript/yarn.lock", "CVE-1", nil, root, nil)
	if len(raws) != 1 || raws[0].target.String() != "6.0.10" {
		t.Fatalf("runtime copy: %v %s", raws, note)
	}

	// The same runtime copy in a yarn 2 lockfile is left alone.
	if err := os.WriteFile(filepath.Join(dir, "yarn.lock"), []byte("__metadata:\n  version: 8\n\n"+lock), 0o644); err != nil {
		t.Fatal(err)
	}
	raws, note = rawsFromTrivy(message, "evaluation/typescript/yarn.lock", "CVE-1", nil, root, nil)
	if len(raws) != 0 || !strings.Contains(note, "yarn 2 or later") {
		t.Fatalf("yarn 2 lockfile: %v %s", raws, note)
	}
	if !directMatches(map[string]any{"devDependencies": map[string]any{"cross-spawn": "6.0.6"}}, lock, "cross-spawn", mustVersion(t, "6.0.6")) {
		t.Fatal("the dev spec is moved with yarn upgrade")
	}
	if !directMatches(map[string]any{"optionalDependencies": map[string]any{"cross-spawn": "6.0.6"}}, lock, "cross-spawn", mustVersion(t, "6.0.6")) {
		t.Fatal("an optional dependency is direct")
	}
	if directDevOnly(map[string]any{"devDependencies": map[string]any{"fsevents": "2.3.3"}, "optionalDependencies": map[string]any{"fsevents": "2.3.3"}}, "fsevents") {
		t.Fatal("an optional dependency ships")
	}
}

func TestConsolidatedTargetFixesEveryAdvisory(t *testing.T) {
	current := mustVersion(t, "1.20.1")
	name := "github.com/example/lib"
	raws := []raw{
		{"go", name, current, mustVersion(t, "1.20.2"), "patch", ".", "A", []version{mustVersion(t, "1.20.2"), mustVersion(t, "1.21.2")}},
		{"go", name, current, mustVersion(t, "1.21.1"), "minor", ".", "B", []version{mustVersion(t, "1.21.1")}},
	}
	out := consolidate(raws)
	if len(out) != 2 || out[0].target.String() != "1.21.2" || out[0].action != "minor" {
		t.Fatalf("1.21.1 is still affected by A: %+v", out)
	}

	// No allowed target fixes both. The patch is opened for A and B stays an
	// alert, instead of claiming to fix B.
	raws = []raw{
		{"go", name, current, mustVersion(t, "1.20.2"), "patch", ".", "A", []version{mustVersion(t, "1.20.2")}},
		{"go", name, current, mustVersion(t, "2.0.0"), "minor", ".", "B", []version{mustVersion(t, "2.0.0")}},
	}
	out = consolidate(raws)
	if len(out) != 1 || out[0].vulnID != "A" || out[0].target.String() != "1.20.2" {
		t.Fatalf("%+v", out)
	}
}

func TestOnlyTrustedPullRequestsCount(t *testing.T) {
	repo := "bucketeer-io/bucketeer"
	prs := []pullRequest{
		{Title: "dependabot", Author: "dependabot[bot]", HeadRepo: repo},
		{Title: "bot", Author: "bucketeer-release-bot[bot]", HeadRepo: repo},
		{Title: "contributor", Author: "someone", HeadRepo: repo, Body: "Image: hack/delete-e2e-data-mysql\n"},
		{Title: "fork", Author: "dependabot[bot]", HeadRepo: "someone/bucketeer"},
	}
	got := trustedPRs(prs, repo, trustedAuthors("bucketeer-release-bot[bot]"))
	if len(got) != 2 || got[0].Title != "dependabot" || got[1].Title != "bot" {
		t.Fatalf("%+v", got)
	}
}

func TestPullRequestWithoutDirectoryCoversTheRoot(t *testing.T) {
	name := "github.com/klauspost/compress"
	target := mustVersion(t, "1.20.2")
	root := []pullRequest{{Title: "build(deps): bump github.com/klauspost/compress from 1.20.1 to 1.20.2"}}
	if !directoryCovered(root, "go", name, target, ".") || directoryCovered(root, "go", name, target, "hack/create-e2e-accounts") {
		t.Fatal("a pull request with no directory covers the root manifest only")
	}

	b := bump{ecosystem: "go", name: name, current: mustVersion(t, "1.20.1"), target: target, action: "patch", directories: []string{"hack/create-e2e-accounts"}, vulnIDs: []string{"GO-1"}}
	own := []pullRequest{{Title: b.title(), Body: b.body()}}
	if directoryCovered(own, "go", name, target, ".") || !directoryCovered(own, "go", name, target, "hack/create-e2e-accounts") {
		t.Fatal("the bot's pull request covers the directories it lists")
	}

	goBump := []pullRequest{{Title: "build: bump Go from 1.26.11 to 1.26.12"}}
	if !directoryCovered(goBump, "stdlib", "stdlib", mustVersion(t, "1.26.12"), "hack/create-e2e-accounts") {
		t.Fatal("a Go bump covers every module")
	}
}

func TestBotPullRequestCoversItsOwnPackageManager(t *testing.T) {
	target := mustVersion(t, "1.2.4")
	cases := []struct {
		name, ecosystem, branch string
		want                    bool
	}{
		{"pnpm fix for pnpm", "pnpm", branchName("pnpm", "dep", target), true},
		{"yarn fix for yarn", "yarn", branchName("yarn", "dep", target), true},
		{"yarn fix does not cover pnpm", "pnpm", branchName("yarn", "dep", target), false},
		{"pnpm fix does not cover yarn", "yarn", branchName("pnpm", "dep", target), false},
		{"dependabot covers both", "pnpm", "dependabot/npm_and_yarn/dep-1.2.4", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := bump{ecosystem: "yarn", name: "dep", current: mustVersion(t, "1.2.3"), target: target, action: "patch", directories: []string{"."}, vulnIDs: []string{"CVE-1"}}
			pr := pullRequest{Title: b.title(), Body: b.body(), HeadRefName: tc.branch}
			if got := directoryCovered([]pullRequest{pr}, tc.ecosystem, "dep", target, "."); got != tc.want {
				t.Fatalf("got %v", got)
			}
			item := b
			item.ecosystem = tc.ecosystem
			if got := samePackage(pr, item); got != tc.want {
				t.Fatalf("samePackage got %v", got)
			}
		})
	}
}

func TestReleaseNotesDoNotCountAsABump(t *testing.T) {
	title := "build(deps): bump cross-spawn from 6.0.6 to 6.0.10 in /evaluation/typescript"
	body := "Bumps [cross-spawn](https://example) from 6.0.6 to 6.0.10.\n<details>\nupgrade 7.x users to 7.1.1\n</details>"
	if requestsBump(title, body, "cross-spawn", mustVersion(t, "7.1.1")) {
		t.Fatal("release note version matched")
	}
	if !requestsBump(title, body, "cross-spawn", mustVersion(t, "6.0.10")) {
		t.Fatal("requested version did not match")
	}
	table := "| [github.com/klauspost/compress](https://example) | `1.20.1` | `1.20.2` |\n"
	if requestsBump("build(deps): bump the dependencies group", table, "github.com/klauspost/compress", mustVersion(t, "1.20.1")) {
		t.Fatal("the From column matched")
	}
	if !requestsBump("build(deps): bump the dependencies group", table, "github.com/klauspost/compress", mustVersion(t, "1.20.2")) {
		t.Fatal("the To column did not match")
	}
	if requestsBump("build(deps): bump the dependencies group", table, "github.com/klauspost/compress", mustVersion(t, "1.20.20")) {
		t.Fatal("a longer version matched")
	}
}

func TestConsolidateCompatibleFixes(t *testing.T) {
	raws := []raw{
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.2"), "patch", ".", "CVE-1", nil},
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.3"), "patch", ".", "CVE-2", nil},
	}
	bumps, skipped := groupBumps(consolidate(raws), nil)
	if len(skipped) != 0 || len(bumps) != 1 || bumps[0].target.String() != "1.20.3" || bumps[0].action != "patch" {
		t.Fatalf("%+v %v", bumps, skipped)
	}
	if strings.Join(bumps[0].vulnIDs, ",") != "CVE-1,CVE-2" {
		t.Fatal(bumps[0].vulnIDs)
	}

	mixed := []raw{
		{"go", "google.golang.org/grpc", mustVersion(t, "1.85.0"), mustVersion(t, "1.85.1"), "patch", ".", "A", nil},
		{"go", "google.golang.org/grpc", mustVersion(t, "1.85.0"), mustVersion(t, "1.86.0"), "minor", ".", "B", nil},
	}
	bumps, _ = groupBumps(consolidate(mixed), nil)
	if len(bumps) != 1 || bumps[0].target.String() != "1.86.0" || bumps[0].action != "minor" {
		t.Fatalf("%+v", bumps)
	}
}

func TestCommaSeparatedFixedVersions(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n\ngo 1.26.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Package: stdlib\nInstalled Version: 1.26.11\nFixed Version: 1.26.12, 1.27.5\n"
	raws, note := rawsFromTrivy(message, "go.mod", "CVE-1", readGoMods(root), root, nil)
	if note != "" || len(raws) != 1 || raws[0].action != "patch" || raws[0].target.String() != "1.26.12" {
		t.Fatalf("%v %s", raws, note)
	}
}

func TestYarnUsesTheInstalledReleaseLine(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"dependencies":{"execa":"5.1.1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := "" +
		"cross-spawn@^6.0.0:\n" +
		"  version \"6.0.6\"\n" +
		"\n" +
		"cross-spawn@^7.0.3:\n" +
		"  version \"7.0.6\"\n" +
		"\n" +
		"execa@^5.0.0:\n" +
		"  version \"5.1.1\"\n" +
		"  dependencies:\n" +
		"    cross-spawn \"^7.0.3\"\n"
	if err := os.WriteFile(filepath.Join(root, "yarn.lock"), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Package: cross-spawn\nInstalled Version: 7.0.6\nFixed Version: 7.1.1\n"
	raws, note := rawsFromTrivy(message, "yarn.lock", "CVE-1", nil, root, nil)
	if note != "" || len(raws) != 1 || raws[0].action != "minor" || raws[0].current.String() != "7.0.6" || raws[0].target.String() != "7.1.1" {
		t.Fatalf("%v %s", raws, note)
	}
	manifest := map[string]any{"dependencies": map[string]any{"execa": "5.1.1"}}
	direct, resolutions, moved, err := planYarnUpdate(lock, manifest, "cross-spawn", mustVersion(t, "7.1.1"), "minor")
	if err != nil || direct {
		t.Fatalf("direct=%v err=%v", direct, err)
	}
	if resolutions["**/execa/cross-spawn"] != "7.1.1" {
		t.Fatalf("%v", resolutions)
	}
	if len(moved) != 1 || moved[0].String() != "7.0.6" {
		t.Fatalf("%v", moved)
	}
}

func TestPatchDoesNotMoveAnotherMinor(t *testing.T) {
	lock := "left@1.1.1:\n  version \"1.1.1\"\n\nleft@1.0.9:\n  version \"1.0.9\"\n"
	moved := versionsToMove(lock, "left", mustVersion(t, "1.1.2"), "patch")
	if len(moved) != 1 || moved[0].String() != "1.1.1" {
		t.Fatalf("%v", moved)
	}
}

func TestInstalledCopiesStaySeparate(t *testing.T) {
	raws := []raw{
		{"yarn", "cross-spawn", mustVersion(t, "7.0.6"), mustVersion(t, "7.1.1"), "minor", "evaluation/typescript", "A", nil},
		{"yarn", "cross-spawn", mustVersion(t, "6.0.6"), mustVersion(t, "6.0.10"), "patch", "evaluation/typescript", "B", nil},
	}
	bumps, _ := groupBumps(consolidate(raws), nil)
	if len(bumps) != 2 {
		t.Fatalf("%+v", bumps)
	}
	got := map[string]string{}
	for _, item := range bumps {
		got[item.current.String()] = item.target.String() + " " + item.action
	}
	if got["6.0.6"] != "6.0.10 patch" || got["7.0.6"] != "7.1.1 minor" {
		t.Fatalf("%v", got)
	}
}

func TestHashiCorpModulesAreHeld(t *testing.T) {
	root := t.TempDir()
	mod := "module example\n\ngo 1.26.12\n\nrequire github.com/hashicorp/go-retryablehttp v0.7.7\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	message := "Package: github.com/hashicorp/go-retryablehttp\nInstalled Version: v0.7.7\nFixed Version: 0.7.8\n"
	raws, note := rawsFromTrivy(message, "go.mod", "CVE-1", readGoMods(root), root, nil)
	if len(raws) != 0 || !strings.Contains(note, "HashiCorp") {
		t.Fatalf("%v %s", raws, note)
	}
}

func TestLockfileUpgradeIsChecked(t *testing.T) {
	before := "cross-spawn@^7.0.3:\n  version \"7.0.6\"\n\ncross-spawn@^6.0.0:\n  version \"6.0.6\"\n"
	after := "cross-spawn@^7.0.3:\n  version \"7.1.1\"\n\ncross-spawn@^6.0.0:\n  version \"6.0.6\"\n"
	moved := []version{mustVersion(t, "7.0.6")}
	if err := verifyYarnMoved(before, after, "cross-spawn", mustVersion(t, "7.1.1"), moved); err != nil {
		t.Fatal(err)
	}
	unchanged := "cross-spawn@^7.0.3:\n  version \"7.0.6\"\n\ncross-spawn@^6.0.0:\n  version \"6.0.6\"\n"
	if err := verifyYarnMoved(before, unchanged, "cross-spawn", mustVersion(t, "7.1.1"), moved); err == nil {
		t.Fatal("an unchanged lockfile was accepted")
	}
}

func TestBroadResolutionDoesNotHideTheFix(t *testing.T) {
	lock := "" +
		"seroval@^1.6.0:\n  version \"1.6.3\"\n\n" +
		"solid-js@^1.0.0:\n  version \"1.8.0\"\n  dependencies:\n    seroval \"^1.6.0\"\n"
	existing := map[string]string{"seroval": "^1.6.3"}
	extra := map[string]string{"**/solid-js/seroval": "1.6.4"}
	pins := mergeResolutionPins(existing, extra, lock, "seroval", mustVersion(t, "1.6.4"), []version{mustVersion(t, "1.6.3")})
	if pins["seroval"] != "1.6.4" {
		t.Fatalf("broad pin left behind: %v", pins)
	}

	split := "" +
		"seroval@^1.6.0:\n  version \"1.6.3\"\n\n" +
		"seroval@^1.5.0:\n  version \"1.5.0\"\n\n" +
		"solid-js@^1.0.0:\n  version \"1.8.0\"\n  dependencies:\n    seroval \"^1.6.0\"\n\n" +
		"older@^1.0.0:\n  version \"1.0.0\"\n  dependencies:\n    seroval \"^1.5.0\"\n"
	pins = mergeResolutionPins(existing, extra, split, "seroval", mustVersion(t, "1.6.4"), []version{mustVersion(t, "1.6.3")})
	if _, ok := pins["seroval"]; ok {
		t.Fatalf("broad pin still covers both lines: %v", pins)
	}
	if pins["**/solid-js/seroval"] != "1.6.4" || pins["**/older/seroval"] != "1.5.0" {
		t.Fatalf("%v", pins)
	}
}

func TestDirectDependencyMovesWithItsResolution(t *testing.T) {
	for _, spec := range []string{"1.4.5", "^1.4.1"} {
		lock := "node-forge@" + spec + ":\n  version \"1.4.5\"\n"
		text := "{\n  \"dependencies\": {\n    \"node-forge\": \"" + spec + "\"\n  },\n" +
			"  \"resolutions\": {\n    \"**/selfsigned/node-forge\": \"" + spec + "\",\n    \"node-forge\": \"" + spec + "\"\n  }\n}\n"
		var manifest map[string]any
		if err := json.Unmarshal([]byte(text), &manifest); err != nil {
			t.Fatal(err)
		}
		target := mustVersion(t, "1.5.0")
		direct, resolutions, moved, err := planYarnUpdate(lock, manifest, "node-forge", target, "minor")
		if err != nil || !direct || len(resolutions) != 0 {
			t.Fatalf("direct=%v resolutions=%v err=%v", direct, resolutions, err)
		}
		got, pinned, err := pinDirectWithResolution(text, lock, "node-forge", target, resolutions, moved)
		if err != nil || !pinned {
			t.Fatalf("pinned=%v err=%v", pinned, err)
		}
		if want := strings.ReplaceAll(text, spec, "1.5.0"); got != want {
			t.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	}

	for key, want := range map[string]bool{
		"node-forge": true, "**/node-forge": true, "**/selfsigned/node-forge": true, "**/@a/b/node-forge": true,
		"**/@a/node-forge": false, "@a/node-forge": false, "node-forge/other": false, "not-node-forge": false,
	} {
		if got := resolutionSelects(key, "node-forge"); got != want {
			t.Errorf("%s: %v", key, got)
		}
	}

	// Without a resolution for the package, yarn upgrade makes the change.
	text := `{"dependencies": {"node-forge": "1.4.5"}, "resolutions": {"other": "1.0.0"}}`
	got, pinned, err := pinDirectWithResolution(text, "node-forge@1.4.5:\n  version \"1.4.5\"\n", "node-forge",
		mustVersion(t, "1.5.0"), nil, []version{mustVersion(t, "1.4.5")})
	if err != nil || pinned || got != text {
		t.Fatalf("pinned=%v err=%v\n%s", pinned, err, got)
	}
}

// A resolution past the target is not what holds the old copy, and it is not
// lowered to the target.
func TestResolutionPastTheTargetIsKept(t *testing.T) {
	target, moved := mustVersion(t, "1.5.0"), []version{mustVersion(t, "1.4.5")}
	for _, value := range []string{"1.6.0", "^1.6.0"} {
		lock := "node-forge@1.4.5:\n  version \"1.4.5\"\n\nnode-forge@" + value + ":\n  version \"1.6.0\"\n"
		text := `{"dependencies": {"node-forge": "1.4.5"}, "resolutions": {"node-forge": "` + value + `"}}`
		got, pinned, err := pinDirectWithResolution(text, lock, "node-forge", target, nil, moved)
		if err != nil || pinned || got != text {
			t.Fatalf("pinned=%v err=%v\n%s", pinned, err, got)
		}
		pins := mergeResolutionPins(map[string]string{"node-forge": value, "**/a/node-forge": "1.4.5"}, nil, lock, "node-forge", target, moved)
		if pins["node-forge"] != value || pins["**/a/node-forge"] != "1.5.0" {
			t.Fatalf("%v", pins)
		}
	}
}

func TestResolutionsAreReadFromTheProjectOnly(t *testing.T) {
	text := `{"dependencies": {"resolutions": "1.0.0"}, "scripts": {"resolutions": "echo ready"}}`
	if _, _, _, ok, err := findResolutions(text); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	updated, err := upsertResolutions(text, map[string]string{"a": "1.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	found, _, _, ok, err := findResolutions(updated)
	if err != nil || !ok || found["a"] != "1.0.1" || !strings.Contains(updated, `"resolutions": "echo ready"`) {
		t.Fatalf("found=%v ok=%v err=%v\n%s", found, ok, err, updated)
	}
	if _, _, _, _, err := findResolutions(`{"resolutions": "x"}`); err == nil {
		t.Fatal("resolutions that are not an object were accepted")
	}
}

func TestSelectorDoesNotCrossReleaseLines(t *testing.T) {
	lock := "" +
		"ansi-regex@^4.0.0:\n  version \"4.1.0\"\n\n" +
		"ansi-regex@^6.0.0:\n  version \"6.0.1\"\n\n" +
		"strip-ansi@^5.0.0:\n  version \"5.2.0\"\n  dependencies:\n    ansi-regex \"^4.0.0\"\n\n" +
		"strip-ansi@^7.0.0:\n  version \"7.0.1\"\n  dependencies:\n    ansi-regex \"^6.0.0\"\n"
	if selectorIsSafe(lock, "strip-ansi", "ansi-regex", mustVersion(t, "6.0.2"), []version{mustVersion(t, "6.0.1")}) {
		t.Fatal("one parent name selects both release lines")
	}
	_, _, _, err := planYarnUpdate(lock, map[string]any{}, "ansi-regex", mustVersion(t, "6.0.2"), "patch")
	if err == nil || !strings.Contains(err.Error(), "another release line") {
		t.Fatal(err)
	}
	before := lock
	after := "" +
		"ansi-regex@^4.0.0:\n  version \"4.1.0\"\n\n" +
		"ansi-regex@^6.0.0:\n  version \"6.0.2\"\n\n" +
		"strip-ansi@^5.0.0:\n  version \"5.2.0\"\n  dependencies:\n    ansi-regex \"^4.0.0\"\n\n" +
		"strip-ansi@^7.0.0:\n  version \"7.0.1\"\n  dependencies:\n    ansi-regex \"^6.0.0\"\n"
	// The 4.x edge is unchanged, so the edge check passes even though a shared
	// selector would have been refused before install.
	if err := verifyYarnEdges(before, after, "ansi-regex", mustVersion(t, "6.0.2"), []version{mustVersion(t, "6.0.1")}); err != nil {
		t.Fatal(err)
	}
	movedBoth := "" +
		"ansi-regex@^6.0.0:\n  version \"6.0.2\"\n\n" +
		"strip-ansi@^5.0.0:\n  version \"5.2.0\"\n  dependencies:\n    ansi-regex \"^6.0.0\"\n\n" +
		"strip-ansi@^7.0.0:\n  version \"7.0.1\"\n  dependencies:\n    ansi-regex \"^6.0.0\"\n"
	if err := verifyYarnEdges(before, movedBoth, "ansi-regex", mustVersion(t, "6.0.2"), []version{mustVersion(t, "6.0.1")}); err == nil {
		t.Fatal("an excluded edge was allowed to move")
	}
}

func TestRaisedGoMinorIsRejected(t *testing.T) {
	before := "module example\n\ngo 1.26.12\n"
	if raisedGoMinor(before, "module example\n\ngo 1.26.12\n") {
		t.Fatal("same minor was rejected")
	}
	if !raisedGoMinor(before, "module example\n\ngo 1.27.0\n") {
		t.Fatal("next minor was accepted")
	}
	if !raisedGoMinor(before, "module example\n\ngo 1.26.12\n\ntoolchain go1.27.1\n") {
		t.Fatal("toolchain minor was accepted")
	}
}

func TestUncalledGovulncheckIsSkipped(t *testing.T) {
	message := "Your code imports 1 vulnerable package (golang.org/x/net), but doesn’t appear to call any of the vulnerable symbols."
	if govulncheckReachable(message) {
		t.Fatal("import finding treated as reachable")
	}
	raws, note := rawsFromGovulncheck(message, "go.mod", "GO-2026-1", osvAdvisory{}, nil, nil)
	if len(raws) != 0 || !strings.Contains(note, "not called") {
		t.Fatalf("%v %s", raws, note)
	}
}

func TestModuleUpgradeStaysInPlannedDirectories(t *testing.T) {
	installed := map[string]version{
		".":                        mustVersion(t, "0.62.0"),
		"hack/create-e2e-accounts": mustVersion(t, "0.35.0"),
	}
	got := directoriesToUpgrade(installed, []string{"."}, mustVersion(t, "0.64.0"))
	if len(got) != 1 || got[0] != "." {
		t.Fatalf("%v", got)
	}
}

func TestModuleFixBumpsTheImageTag(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "hack", "delete-e2e-data-mysql")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("TAG=v0.0.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := bumpImageTags(root, []string{"hack/delete-e2e-data-mysql"}, nil, &bump{}); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != "TAG=v0.0.12\n" {
		t.Fatal(string(text))
	}
}

func TestImageTagBumpsAreSerialized(t *testing.T) {
	root := t.TempDir()
	mysql := filepath.Join(root, "hack", "delete-e2e-data-mysql")
	postgres := filepath.Join(root, "hack", "delete-e2e-data-postgres")
	for _, dir := range []string{mysql, postgres} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("TAG=v0.0.11\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(mysql, "Dockerfile"), []byte("FROM golang:1.26.11\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bumps := []bump{
		{ecosystem: "go", name: "github.com/a/a", current: mustVersion(t, "1.0.0"), target: mustVersion(t, "1.0.1"), action: "patch", directories: []string{"hack/delete-e2e-data-mysql"}, vulnIDs: []string{"GO-1"}},
		{ecosystem: "go", name: "github.com/b/b", current: mustVersion(t, "1.0.0"), target: mustVersion(t, "1.0.1"), action: "patch", directories: []string{"hack/delete-e2e-data-mysql"}, vulnIDs: []string{"GO-2"}},
		{ecosystem: "yarn", name: "js-yaml", current: mustVersion(t, "4.1.0"), target: mustVersion(t, "4.1.1"), action: "patch", directories: []string{"ui/dashboard"}, vulnIDs: []string{"GHSA-1"}},
		{ecosystem: "go", name: "github.com/c/c", current: mustVersion(t, "1.0.0"), target: mustVersion(t, "1.0.1"), action: "patch", directories: []string{"hack/delete-e2e-data-postgres"}, vulnIDs: []string{"GO-3"}},
	}
	ready, notes := releaseImageTags(root, bumps, nil)
	if len(notes) != 0 || len(ready) != 4 {
		t.Fatalf("held none: ready=%d notes=%v", len(ready), notes)
	}
	plan, waiting := takeImagePlan(ready, 5, nil)
	if len(plan) != 3 || len(waiting) != 1 || plan[0].name != "github.com/a/a" || plan[1].name != "js-yaml" || plan[2].name != "github.com/c/c" {
		t.Fatalf("plan=%v waiting=%v", plan, waiting)
	}
	if !strings.Contains(plan[0].body(), "Image: hack/delete-e2e-data-mysql") || strings.Contains(plan[1].body(), "Image:") {
		t.Fatal(plan[0].body(), plan[1].body())
	}
	// A bump that is rejected never opens a pull request, so it must not keep
	// the tag. The next bump for that image is still eligible.
	claimed := map[string]bool{}
	if imageConflict(ready[1], claimed) != "" {
		t.Fatal(imageConflict(ready[1], claimed))
	}
	claimImages(claimed, plan[0].images)
	if imageConflict(ready[1], claimed) != "hack/delete-e2e-data-mysql" {
		t.Fatal(imageConflict(ready[1], claimed))
	}

	held := []pullRequest{{Body: "Security-Fix: patch\nImage: hack/delete-e2e-data-postgres\n"}}
	ready, notes = releaseImageTags(root, bumps[3:], held)
	if len(ready) != 0 || len(notes) != 1 {
		t.Fatalf("held: ready=%d notes=%v", len(ready), notes)
	}

	stdlib := []bump{{ecosystem: "stdlib", name: "stdlib", current: mustVersion(t, "1.26.11"), target: mustVersion(t, "1.26.12"), action: "patch", vulnIDs: []string{"GO-4"}}}
	ready, notes = releaseImageTags(root, stdlib, nil)
	if len(notes) != 0 || len(ready) != 1 || len(ready[0].images) != 1 || ready[0].images[0] != "hack/delete-e2e-data-mysql" {
		t.Fatalf("stdlib ready=%+v notes=%v", ready, notes)
	}
}

func TestResolutionsAreInsertedWithoutRewritingTheManifest(t *testing.T) {
	original := "{\n  \"dependencies\": {\n    \"execa\": \"5.1.1\"\n  }\n}\n"
	updated, err := upsertResolutions(original, map[string]string{"execa/cross-spawn": "7.1.1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(updated, "\"execa\": \"5.1.1\"") || !strings.Contains(updated, "\"execa/cross-spawn\": \"7.1.1\"") {
		t.Fatal(updated)
	}
	again, err := upsertResolutions(updated, map[string]string{"execa/cross-spawn": "7.1.2"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(again, "7.1.1") || !strings.Contains(again, "7.1.2") {
		t.Fatal(again)
	}
}

func TestOrphanBranchIsRemoved(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	remote := filepath.Join(t.TempDir(), "remote.git")
	origin := t.TempDir()
	git := func(dir string, args ...string) {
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
	}
	git("", "init", "--bare", "--initial-branch=main", remote)
	git(origin, "init", "--initial-branch=main")
	git(origin, "remote", "add", "origin", remote)
	if err := os.WriteFile(filepath.Join(origin, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(origin, "add", "README")
	git(origin, "commit", "-m", "init")
	git(origin, "checkout", "-b", "security-fix/example-1.2.3")
	git(origin, "push", "--set-upstream", "origin", "security-fix/example-1.2.3")
	if err := deleteRemoteBranchIfPresent(origin, "security-fix/example-1.2.3"); err != nil {
		t.Fatal(err)
	}
	exists, err := remoteBranchExists(origin, "security-fix/example-1.2.3")
	if err != nil || exists {
		t.Fatalf("exists=%v err=%v", exists, err)
	}
	if err := deleteRemoteBranchIfPresent(origin, "security-fix/example-1.2.3"); err != nil {
		t.Fatal(err)
	}
}

func TestOutOfPolicy(t *testing.T) {
	v := func(s string) version { return mustVersion(t, s) }
	cases := []struct {
		name      string
		installed map[string]version
		fixes     []version
		toolchain bool
		want      string
	}{
		{"allowed patch", map[string]version{".": v("1.2.3")}, []version{v("1.2.4")}, false, ""},
		{"allowed minor", map[string]version{".": v("1.2.3")}, []version{v("1.5.0")}, false, ""},
		{"already fixed", map[string]version{".": v("1.2.4")}, []version{v("1.2.4")}, false, ""},
		{"major", map[string]version{".": v("5.28.4")}, []version{v("7.5.0")}, false, reasonMajor},
		{"large 0.x jump", map[string]version{".": v("0.10.0")}, []version{v("0.40.0")}, false, reasonLargeJump},
		{"next Go minor", map[string]version{".": v("1.25.9")}, []version{v("1.26.2")}, true, reasonGoMinor},
		{"one directory can be fixed, the other cannot", map[string]version{".": v("5.0.0"), "web": v("7.4.0")}, []version{v("7.5.0")}, false, reasonMajor},
		{"Go a minor behind in one module", map[string]version{".": v("1.26.11"), "hack": v("1.25.9")}, []version{v("1.26.12")}, true, reasonGoMinor},
		{"Go already fixed on its line", map[string]version{".": v("1.26.12")}, []version{v("1.26.12"), v("1.27.5")}, true, ""},
		{"no fixed release", map[string]version{".": v("1.2.3")}, nil, false, reasonNoFix},
		{"not installed here", map[string]version{}, nil, false, ""},
		{"major wins over a large jump", map[string]version{".": v("0.1.0"), "web": v("1.0.0")}, []version{v("0.40.0"), v("2.0.0")}, false, reasonMajor},
	}
	for _, c := range cases {
		if got := outOfPolicy(c.installed, c.fixes, c.toolchain); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAttentionFinding(t *testing.T) {
	now := time.Date(2026, 12, 16, 1, 30, 0, 0, time.UTC)
	alert := codeAlert{HTMLURL: "https://github.com/o/r/security/code-scanning/7", CreatedAt: "2026-12-16T01:05:00Z"}
	alert.Tool.Name = "Trivy"
	alert.Rule.ID = "CVE-2026-1"
	alert.MostRecentInstance.Location.Path = "web/pnpm-lock.yaml"
	alert.MostRecentInstance.Message.Text = "Package: undici\nInstalled Version: 5.28.4\nFixed Version: 7.5.0\n"

	if _, ok := attentionFinding(alert, "skip CVE-2026-1: accepted exception", now, 24*time.Hour); ok {
		t.Fatal("a skip note is not reported")
	}
	item, ok := attentionFinding(alert, attentionPrefix+"CVE-2026-1: the bot only updates go.mod, yarn 1 and pnpm lockfiles, not web/package-lock.json", now, 24*time.Hour)
	if empty, _ := attentionFinding(codeAlert{}, attentionPrefix+"govulncheck: unexpected advisory id", now, 24*time.Hour); empty.IDs == nil {
		t.Fatal("ids must be a list, not null, in the report")
	}
	if !ok || item.Ecosystem != "npm" || item.Package != "undici" || item.Installed != "5.28.4" || item.Fixed != "7.5.0" ||
		item.Reason != "the bot only updates go.mod, yarn 1 and pnpm lockfiles, not web/package-lock.json" || !item.New || item.URL != alert.HTMLURL {
		t.Fatalf("%+v", item)
	}
	alert.CreatedAt = "2026-12-14T01:00:00Z"
	if item, _ := attentionFinding(alert, attentionPrefix+"x: y", now, 24*time.Hour); item.New {
		t.Fatal("an alert from two days ago is not new")
	}

	for severity, want := range map[string]bool{"CRITICAL": true, "HIGH": false} {
		alert.MostRecentInstance.Message.Text = "Package: undici\nInstalled Version: 5.28.4\nVulnerability CVE-2026-1\nSeverity: " + severity + "\nFixed Version: 7.5.0\n"
		if item, _ := attentionFinding(alert, attentionPrefix+"x: y", now, 24*time.Hour); item.Critical != want {
			t.Fatalf("%s: critical is %v", severity, item.Critical)
		}
	}

	var found report
	found.add(finding{Ecosystem: "npm", Package: "undici", Installed: "5.28.4", Reason: "r", IDs: []string{"CVE-1"}, Critical: true})
	found.add(finding{Ecosystem: "npm", Package: "undici", Installed: "5.28.4", Reason: "r", IDs: []string{"GHSA-1"}, New: true})
	found.add(finding{Ecosystem: "npm", Package: "undici", Installed: "5.28.4", Reason: "r", IDs: []string{"CVE-1"}})
	if len(found.Attention) != 1 || strings.Join(found.Attention[0].IDs, ",") != "CVE-1,GHSA-1" || !found.Attention[0].New || !found.Attention[0].Critical {
		t.Fatalf("%+v", found.Attention)
	}
	found.add(finding{Ecosystem: "npm", Package: "undici", Installed: "5.28.4", Fixed: "8.0.0", Reason: "r", IDs: []string{"CVE-2"}})
	if len(found.Attention) != 2 {
		t.Fatalf("a different fixed version is its own item: %+v", found.Attention)
	}
}

func TestPolicyNotes(t *testing.T) {
	v := func(s string) version { return mustVersion(t, s) }
	note := policyNote("undici", "5.28.4", map[string]version{".": v("5.28.4")}, []version{v("7.5.0")}, false, false)
	if note != attentionPrefix+"undici 5.28.4: "+reasonMajor {
		t.Fatal(note)
	}
	if note := policyNote("undici", "7.5.0", map[string]version{".": v("7.5.0")}, []version{v("7.5.0")}, false, false); !strings.HasPrefix(note, "skip ") {
		t.Fatal(note)
	}
	if note := policyNote("undici", "7.4.0", map[string]version{".": v("7.4.0")}, []version{v("7.5.0")}, false, true); note != "" {
		t.Fatal(note)
	}

	// Go 1.26.11 gets the patch; the module on 1.25.9 still needs a person.
	root := t.TempDir()
	hack := filepath.Join(root, "hack")
	if err := os.MkdirAll(hack, 0o755); err != nil {
		t.Fatal(err)
	}
	for dir, goVersion := range map[string]string{root: "1.26.11", hack: "1.25.9"} {
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module m\n\ngo "+goVersion+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	message := "Package: stdlib\nInstalled Version: v1.26.11\nFixed Version: 1.26.12\n"
	raws, note := rawsFromTrivy(message, "go.mod", "CVE-1", readGoMods(root), root, nil)
	if len(raws) != 1 || raws[0].directory != "." || note != attentionPrefix+"stdlib v1.26.11: "+reasonGoMinor+" (in /hack)" {
		t.Fatalf("%v %s", raws, note)
	}

	// "go 1.26" is not a version the bot compares, whatever Trivy reports.
	if err := os.WriteFile(filepath.Join(hack, "go.mod"), []byte("module m\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raws, note = rawsFromTrivy(message, "hack/go.mod", "CVE-1", readGoMods(root), root, nil)
	if len(raws) != 0 || note != attentionPrefix+"stdlib v1.26.11: "+reasonNoRelease {
		t.Fatalf("go 1.26: %v %s", raws, note)
	}
}

func TestBodyAutoMergesAndLinksTheScan(t *testing.T) {
	saved := foundBy
	defer func() { foundBy = saved }()
	foundBy = "Found by [this security scan run](https://github.com/o/r/actions/runs/1)."
	for _, action := range []string{"patch", "minor"} {
		body := bump{ecosystem: "go", name: "golang.org/x/net", current: mustVersion(t, "0.57.0"), target: mustVersion(t, "0.64.0"), action: action, vulnIDs: []string{"GO-1"}}.body()
		if !strings.Contains(body, "auto-merge when CI passes") || !strings.Contains(body, foundBy) {
			t.Fatalf("%s: %s", action, body)
		}
		if header, _, _ := strings.Cut(body, "\n\n"); strings.Contains(header, "actions/runs") {
			t.Fatal("the scan link is not a header line")
		}
	}
}

// A fix the yarn plan refuses is reported as needing a person when the
// alerts are read. Left to the apply step it would fail every run.
func TestYarnFindingsThePlannerRefuses(t *testing.T) {
	manifest := `{"devDependencies": {"bundler": "4.0.0"}}`
	twoLines := "" +
		"bundler@4.0.0:\n  version \"4.0.0\"\n  dependencies:\n    watcher \"^2.0.0\"\n    watcher-legacy \"^1.0.0\"\n\n" +
		"watcher-legacy@^1.0.0:\n  version \"1.0.0\"\n  dependencies:\n    watcher \"^1.0.0\"\n\n" +
		"watcher@^1.0.0:\n  version \"1.4.0\"\n  dependencies:\n    globber \"^3.1.0\"\n\n" +
		"watcher@^2.0.0:\n  version \"2.4.0\"\n  dependencies:\n    globber \"~5.1.0\"\n\n" +
		"globber@^3.1.0:\n  version \"3.1.0\"\n\n" +
		"globber@~5.1.0:\n  version \"5.1.1\"\n"
	oneLine := "" +
		"bundler@4.0.0:\n  version \"4.0.0\"\n  dependencies:\n    watcher \"^2.0.0\"\n\n" +
		"watcher@^2.0.0:\n  version \"2.4.0\"\n  dependencies:\n    globber \"~5.1.0\"\n\n" +
		"globber@~5.1.0:\n  version \"5.1.1\"\n"
	message := "Package: globber\nInstalled Version: 5.1.1\nFixed Version: 5.1.2\n"
	tests := []struct {
		desc     string
		lock     string
		wantRaws int
		wantNote string
	}{
		{
			desc:     "one parent name selects two release lines",
			lock:     twoLines,
			wantNote: attentionPrefix + "globber 5.1.1: the bot cannot update it: watcher/globber would also change another release line",
		},
		{desc: "one release line", lock: oneLine, wantRaws: 1},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "yarn.lock"), []byte(tt.lock), 0o644); err != nil {
				t.Fatal(err)
			}
			raws, note := rawsFromTrivy(message, "yarn.lock", "CVE-1", nil, root, nil)
			if len(raws) != tt.wantRaws || note != tt.wantNote {
				t.Fatalf("raws=%v note=%q", raws, note)
			}
		})
	}
}
