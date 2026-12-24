package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH answers "gh api" from the files in $FAKE, named after the path.
const fakeGH = `#!/usr/bin/env bash
set -euo pipefail
filter=.
raw=
while [ $# -gt 0 ]; do
  case "$1" in
    api|--paginate) ;;
    -H) raw=1; shift ;;
    --jq) filter=$2; shift ;;
    *) path=$1 ;;
  esac
  shift
done
file="$FAKE/$(printf '%s' "$path" | tr '/?&=' '____')"
if [ ! -f "$file" ]; then echo "no answer for $path" >&2; exit 1; fi
if [ -n "$raw" ]; then cat "$file"; else jq -r "$filter" "$file"; fi
`

// TestVerifyBump runs the check that security-auto-merge makes before it
// merges a bump.
func TestVerifyBump(t *testing.T) {
	t.Parallel()
	old, next, head := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("d", 40)
	const file = ".github/workflows/security-fix.yaml"
	two := func(first, second string) string {
		return uses(first) + "\n    uses: bucketeer-io/bucketeer/.github/workflows/x.yaml@" + second + "\n"
	}
	answers := func() map[string]string {
		return map[string]string{
			"repos/o/r/pulls/5": `{"user":{"login":"` + bot + `"},"body":"Security-Bump: ` + next + `","head":{"sha":"` + head +
				`","repo":{"full_name":"o/r"}},"base":{"sha":"basesha","ref":"main","repo":{"default_branch":"main"}}}`,
			"repos/o/r/compare/basesha..." + head + "?per_page=1":                        `{"merge_base_commit":{"sha":"forked"}}`,
			"repos/o/r/pulls/5/files?per_page=100":                                       `[{"status":"modified","filename":"` + file + `"}]`,
			"repos/o/r/contents/" + file + "?ref=forked":                                 two(old, old),
			"repos/o/r/contents/" + file + "?ref=" + head:                                two(next, next),
			"repos/bucketeer-io/bucketeer/compare/" + next + "...main?per_page=1":        `{"status":"ahead"}`,
			"repos/bucketeer-io/bucketeer/compare/" + old + "..." + next + "?per_page=1": `{"status":"ahead"}`,
		}
	}
	pr := "repos/o/r/pulls/5"
	changed := "repos/o/r/contents/" + file + "?ref=" + head
	for name, test := range map[string]struct {
		edit func(map[string]string)
		want bool
	}{
		"only the SHAs":  {func(map[string]string) {}, true},
		"another author": {func(a map[string]string) { a[pr] = strings.Replace(a[pr], bot, "someone", 1) }, false},
		"a fork":         {func(a map[string]string) { a[pr] = strings.Replace(a[pr], `"full_name":"o/r"`, `"full_name":"x/r"`, 1) }, false},
		"another base":   {func(a map[string]string) { a[pr] = strings.Replace(a[pr], `"ref":"main"`, `"ref":"dev"`, 1) }, false},
		"a manual bump": {func(a map[string]string) {
			a[pr] = strings.Replace(a[pr], "Security-Bump:", "Security-Bump-Manual:", 1)
		}, false},
		"a newer push":   {func(a map[string]string) { a[pr] = strings.Replace(a[pr], head, next, 1) }, false},
		"another line":   {func(a map[string]string) { a[changed] = strings.Replace(a[changed], "keep", "kept", 1) }, false},
		"another action": {func(a map[string]string) { a[changed] = strings.Replace(a[changed], "ccc", "ddd", 1) }, false},
		"another path": {func(a map[string]string) {
			a[changed] = strings.Replace(a[changed], "actions/security-fix", "actions/other", 1)
		}, false},
		"a tag":    {func(a map[string]string) { a[changed] = strings.Replace(a[changed], next, "main", 1) }, false},
		"two SHAs": {func(a map[string]string) { a[changed] = two(next, old) }, false},
		"an added file": {func(a map[string]string) {
			a["repos/o/r/pulls/5/files?per_page=100"] = `[{"status":"added","filename":"` + file + `"}]`
		}, false},
		"no files": {func(a map[string]string) { a["repos/o/r/pulls/5/files?per_page=100"] = `[]` }, false},
		"another folder": {func(a map[string]string) {
			a["repos/o/r/pulls/5/files?per_page=100"] = `[{"status":"modified","filename":"main.go"}]`
		}, false},
		"a SHA not on main": {func(a map[string]string) {
			a["repos/bucketeer-io/bucketeer/compare/"+next+"...main?per_page=1"] = `{"status":"diverged"}`
		}, false},
		"an older SHA": {func(a map[string]string) {
			a["repos/bucketeer-io/bucketeer/compare/"+old+"..."+next+"?per_page=1"] = `{"status":"behind"}`
		}, false},
		"an API error": {func(a map[string]string) { delete(a, changed) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write := func(path, text string, mode os.FileMode) {
				if err := os.WriteFile(filepath.Join(dir, path), []byte(text), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("gh", fakeGH, 0o755)
			write("output", "", 0o644)
			data := answers()
			test.edit(data)
			for path, answer := range data {
				write(strings.NewReplacer("/", "_", "?", "_", "&", "_", "=", "_").Replace(path), answer, 0o644)
			}
			cmd := exec.Command("bash", "../../.github/actions/security-auto-merge/verify-bump.sh")
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "FAKE="+dir, "GITHUB_OUTPUT="+filepath.Join(dir, "output"),
				"REPO=o/r", "NUMBER=5", "HEAD_SHA="+head, "BOT="+bot, "GH_TOKEN=x")
			log, _ := cmd.CombinedOutput()
			output, _ := os.ReadFile(filepath.Join(dir, "output"))
			if got := string(output) == "merge=true\n"; got != test.want {
				t.Errorf("merge = %t, want %t\n%s", got, test.want, log)
			}
			if !test.want && name != "an API error" && !strings.Contains(string(log), "Left for a person") {
				t.Errorf("no reason was given: %s", log)
			}
		})
	}
}
