package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.2"), "patch", ".", "CVE-1"},
		{"go", "github.com/klauspost/compress", mustVersion(t, "1.20.1"), mustVersion(t, "1.20.2"), "patch", "hack/create-e2e-accounts", "GO-1"},
	}
	bumps, skipped := groupBumps(raws, nil, nil)
	if len(skipped) != 0 || len(bumps) != 1 {
		t.Fatalf("bumps=%d skipped=%v", len(bumps), skipped)
	}
	if bumps[0].action != "patch" || strings.Join(bumps[0].vulnIDs, ",") != "CVE-1,GO-1" {
		t.Fatalf("%+v", bumps[0])
	}
	if !strings.Contains(bumps[0].body(), markerPatch) {
		t.Fatal(bumps[0].body())
	}

	bumps, skipped = groupBumps(raws[:1], []string{"build(deps): bump github.com/klauspost/compress from 1.20.1 to 1.20.2"}, nil)
	if len(bumps) != 0 || len(skipped) != 1 {
		t.Fatalf("existing pr: bumps=%d skipped=%v", len(bumps), skipped)
	}

	minor := []raw{{"go", "google.golang.org/grpc", mustVersion(t, "1.85.0"), mustVersion(t, "1.86.0"), "minor", ".", "GO-9"}}
	bumps, _ = groupBumps(minor, nil, nil)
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
	raws, note := rawsFromGovulncheck(message, "GO-2026-7051", advisory, versions, nil)
	if note != "" || len(raws) != 1 || raws[0].name != "golang.org/x/net" || raws[0].action != "minor" {
		t.Fatalf("%v %s", raws, note)
	}
	raws, note = rawsFromGovulncheck(message, "GO-2026-7051", advisory, versions, map[string]bool{"CVE-2026-1": true})
	if len(raws) != 0 || !strings.Contains(note, "accepted exception") {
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
}
