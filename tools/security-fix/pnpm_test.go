package main

import (
	"crypto/sha512"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// pnpmWorkspaceLock is a lockfile 9 of a workspace with two projects:
//   - the root has lib in dependencies, tool in devDependencies, and lone
//     only in devDependencies;
//   - app has lib in devDependencies and tool in dependencies;
//   - lib depends on dep 1.2.3, tool depends on dep 1.2.3 and on lone 2.0.0
//     through another copy, and old depends on dep 2.0.0.
const pnpmWorkspaceLock = `lockfileVersion: '9.0'

settings:
  autoInstallPeers: false

overrides:
  vite: ^7.3.8

importers:

  .:
    dependencies:
      lib:
        specifier: ^1.0.0
        version: 1.0.0
    devDependencies:
      tool:
        specifier: 3.0.0
        version: 3.0.0(lib@1.0.0)
      lone:
        specifier: ^1.0.0
        version: 1.0.0

  packages/app:
    dependencies:
      tool:
        specifier: ^3.0.0
        version: 3.0.0(lib@1.0.0)
      root:
        specifier: workspace:*
        version: link:../..
    devDependencies:
      lib:
        specifier: ^1.0.0
        version: 1.0.0

packages:

  dep@1.2.3:
    resolution: {integrity: sha512-a}

  dep@2.0.0:
    resolution: {integrity: sha512-b}

  lib@1.0.0:
    resolution: {integrity: sha512-c}

  lone@1.0.0:
    resolution: {integrity: sha512-d}

  lone@2.0.0:
    resolution: {integrity: sha512-e}

  old@1.0.0:
    resolution: {integrity: sha512-f}

  tool@3.0.0:
    resolution: {integrity: sha512-g}
    peerDependencies:
      lib: ^1.0.0

snapshots:

  dep@1.2.3: {}

  dep@2.0.0: {}

  lib@1.0.0:
    dependencies:
      dep: 1.2.3

  lone@1.0.0: {}

  lone@2.0.0: {}

  old@1.0.0:
    dependencies:
      dep: 2.0.0

  tool@3.0.0(lib@1.0.0):
    dependencies:
      dep: 1.2.3
      lib: 1.0.0
      lone: 2.0.0
`

// pnpmSingleLock6 is a lockfile 6 of one project, from pnpm 8.
const pnpmSingleLock6 = `lockfileVersion: '6.0'

dependencies:
  lib:
    specifier: ^1.0.0
    version: 1.0.0

devDependencies:
  lone:
    specifier: ^1.0.0
    version: 1.0.0

packages:

  /dep@1.2.3:
    resolution: {integrity: sha512-a}
    dev: false

  /lib@1.0.0:
    resolution: {integrity: sha512-c}
    dependencies:
      dep: 1.2.3
    dev: false

  /lone@1.0.0:
    resolution: {integrity: sha512-d}
    dev: true
`

func mustPnpmLock(t *testing.T, text string) pnpmLock {
	t.Helper()
	lock, err := parsePnpmLock(text)
	if err != nil {
		t.Fatal(err)
	}
	return lock
}

func versionTexts(list []version) []string {
	out := []string{}
	for _, item := range list {
		out = append(out, item.String())
	}
	return out
}

func TestParsePnpmLock(t *testing.T) {
	envDoc := "---\nlockfileVersion: '9.0'\n\nimporters:\n\n  .:\n    configDependencies: {}\n\n---\n"
	cases := []struct {
		name      string
		text      string
		pkg       string
		versions  []string
		importers []string
		err       string
	}{
		{"lockfile 9 workspace", pnpmWorkspaceLock, "dep", []string{"1.2.3", "2.0.0"}, []string{".", "packages/app"}, ""},
		{"lockfile 6 single project", pnpmSingleLock6, "dep", []string{"1.2.3"}, []string{"."}, ""},
		{"lockfile 6 numeric version", strings.Replace(pnpmSingleLock6, "'6.0'", "6.0", 1), "lib", []string{"1.0.0"}, []string{"."}, ""},
		{"environment document first", envDoc + pnpmWorkspaceLock, "lone", []string{"1.0.0", "2.0.0"}, []string{".", "packages/app"}, ""},
		{"lockfile 5", "lockfileVersion: 5.4\n", "", nil, nil, `unsupported pnpm lockfile version "5.4"`},
		{"no version", "importers: {}\n", "", nil, nil, `unsupported pnpm lockfile version ""`},
		{"not YAML", "lockfileVersion: [\n", "", nil, nil, "cannot be read"},
		{"empty", "", "", nil, nil, "is empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lock, err := parsePnpmLock(tc.text)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := versionTexts(lock.versions(tc.pkg)); !reflect.DeepEqual(got, tc.versions) {
				t.Errorf("versions of %s: got %v, want %v", tc.pkg, got, tc.versions)
			}
			set := map[string]bool{}
			for id := range lock.importers {
				set[id] = true
			}
			if got := sortedKeys(set); !reflect.DeepEqual(got, tc.importers) {
				t.Errorf("importers: got %v, want %v", got, tc.importers)
			}
		})
	}
}

func TestPnpmRefKeyAndPeers(t *testing.T) {
	refs := []struct {
		dep, ref, pkg, ver string
	}{
		{"dep", "1.2.3", "dep", "1.2.3"},
		{"dep", "1.2.3(peer@1.0.0)(other@2.0.0)", "dep", "1.2.3"},
		{"alias", "dep@1.2.3", "dep", "1.2.3"},
		{"alias", "npm:@scope/dep@1.2.3", "@scope/dep", "1.2.3"},
		{"archive", "7zip-bin@5.2.0", "7zip-bin", "5.2.0"},
		{"dep", "1.2.3-rc.1(p@1.0.0)", "dep", "1.2.3-rc.1"},
		{"dep", "/dep@1.2.3(peer@1.0.0)", "dep", "1.2.3"},
		{"root", "link:../..", "root", "link:../.."},
		{"dep", "1.2.3-beta.1", "dep", "1.2.3-beta.1"},
	}
	for _, tc := range refs {
		if pkg, ver := pnpmRef(tc.dep, tc.ref); pkg != tc.pkg || ver != tc.ver {
			t.Errorf("pnpmRef(%s, %s) = %s %s", tc.dep, tc.ref, pkg, ver)
		}
	}
	keys := map[string][3]string{
		"@scope/a@1.2.3(b@2.0.0)": {"@scope/a", "1.2.3", "(b@2.0.0)"},
		"/a@1.2.3":                {"a", "1.2.3", ""},
		"a@2.0.0-rc.1":            {"a", "2.0.0-rc.1", ""},
		"a@file:../a":             {"a", "file:../a", ""},
	}
	for key, want := range keys {
		name, ver, peers := splitPnpmKey(key)
		if [3]string{name, ver, peers} != want {
			t.Errorf("splitPnpmKey(%s) = %s %s %s", key, name, ver, peers)
		}
	}
	if got := topPeers("(a@1.0.0(b@2.0.0))(c@3.0.0)"); !reflect.DeepEqual(got, []string{"a@1.0.0", "c@3.0.0"}) {
		t.Errorf("topPeers: %v", got)
	}
}

func TestPnpmDevOnly(t *testing.T) {
	workspace := mustPnpmLock(t, pnpmWorkspaceLock)
	single := mustPnpmLock(t, pnpmSingleLock6)
	cases := []struct {
		name      string
		lock      pnpmLock
		pkg       string
		installed string
		want      bool
	}{
		{"only in a devDependencies", workspace, "lone", "1.0.0", true},
		{"another copy pulled in by a package", workspace, "lone", "2.0.0", false},
		{"dev in one project, runtime in another", workspace, "lib", "1.0.0", false},
		{"runtime in one project, dev in another", workspace, "tool", "3.0.0", false},
		{"transitive only", workspace, "dep", "1.2.3", false},
		{"not installed", workspace, "lone", "9.9.9", false},
		{"lockfile 6 dev dependency", single, "lone", "1.0.0", true},
		{"lockfile 6 runtime dependency", single, "lib", "1.0.0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.lock.devOnly(tc.pkg, mustVersion(t, tc.installed)); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPnpmManagerVersion(t *testing.T) {
	cases := []struct {
		spec any
		want string
		ok   bool
	}{
		{"pnpm@10.5.2", "10.5.2", true},
		{"pnpm@9.15.0+sha512.abc", "9.15.0", true},
		{"yarn@1.22.22", "", false},
		{"pnpm@latest", "", false},
		{nil, "", false},
	}
	for _, tc := range cases {
		manifest := map[string]any{}
		if tc.spec != nil {
			manifest["packageManager"] = tc.spec
		}
		got, err := pnpmManagerVersion(manifest)
		if (err == nil) != tc.ok || (tc.ok && got.String() != tc.want) {
			t.Errorf("%v: got %s %v", tc.spec, got, err)
		}
	}
}

func writePnpmRepo(t *testing.T, dir, lock, manifest string) string {
	t.Helper()
	root := t.TempDir()
	full := filepath.Join(root, filepath.FromSlash(dir))
	if err := os.MkdirAll(full, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, pnpmLockName), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	if manifest != "" {
		if err := os.WriteFile(filepath.Join(full, "package.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestTrivyPnpmFinding(t *testing.T) {
	const manifest = `{"packageManager": "pnpm@10.5.2"}`
	message := func(pkg, installed, fixed string) string {
		return "Package: " + pkg + "\nInstalled Version: " + installed + "\nFixed Version: " + fixed + "\n"
	}
	cases := []struct {
		name     string
		dir      string
		lock     string
		manifest string
		message  string
		path     string
		wantRaws []string
		note     string
	}{
		{"transitive patch", ".", pnpmWorkspaceLock, manifest, message("dep", "1.2.3", "1.2.4"), "pnpm-lock.yaml", []string{"pnpm dep 1.2.3 1.2.4 patch ."}, ""},
		{"in a subdirectory", "web", pnpmWorkspaceLock, manifest, message("dep", "1.2.3", "1.3.0"), "web/pnpm-lock.yaml", []string{"pnpm dep 1.2.3 1.3.0 minor web"}, ""},
		{"dev-only dependency", ".", pnpmWorkspaceLock, manifest, message("lone", "1.0.0", "1.0.1"), "pnpm-lock.yaml", nil, "skip CVE-1: lone is a dev dependency"},
		{"dev copy also pulled in", ".", pnpmWorkspaceLock, manifest, message("lone", "2.0.0", "2.0.1"), "pnpm-lock.yaml", []string{"pnpm lone 2.0.0 2.0.1 patch ."}, ""},
		{"not in the lockfile", ".", pnpmWorkspaceLock, manifest, message("dep", "1.2.2", "1.2.4"), "pnpm-lock.yaml", nil, "skip CVE-1: installed version 1.2.2 is not in pnpm-lock.yaml"},
		{"major fix", ".", pnpmWorkspaceLock, manifest, message("dep", "1.2.3", "3.0.0"), "pnpm-lock.yaml", nil, attentionPrefix + "dep 1.2.3: " + reasonMajor},
		{"unsupported lockfile", ".", "lockfileVersion: 5.4\n", manifest, message("dep", "1.2.3", "1.2.4"), "pnpm-lock.yaml", nil, attentionPrefix + `CVE-1: unsupported pnpm lockfile version "5.4"`},
		{"no packageManager", ".", pnpmWorkspaceLock, `{}`, message("dep", "1.2.3", "1.2.4"), "pnpm-lock.yaml", nil, attentionPrefix + "CVE-1: ./package.json does not name a pnpm version in packageManager"},
		{"no package.json", ".", pnpmWorkspaceLock, "", message("dep", "1.2.3", "1.2.4"), "pnpm-lock.yaml", nil, attentionPrefix + "CVE-1: . has no package.json"},
		{"unexpected name", ".", pnpmWorkspaceLock, manifest, message("dep;rm", "1.2.3", "1.2.4"), "pnpm-lock.yaml", nil, attentionPrefix + "CVE-1: unexpected npm package dep;rm"},
		{"other lockfile", ".", pnpmWorkspaceLock, manifest, message("dep", "1.2.3", "1.2.4"), "package-lock.json", nil, attentionPrefix + "CVE-1: the bot only updates go.mod, yarn 1 and pnpm lockfiles, not package-lock.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writePnpmRepo(t, tc.dir, tc.lock, tc.manifest)
			raws, note := rawsFromTrivy(tc.message, tc.path, "CVE-1", nil, root, nil)
			var got []string
			for _, item := range raws {
				got = append(got, strings.Join([]string{item.ecosystem, item.name, item.current.String(), item.target.String(), item.action, item.directory}, " "))
			}
			if !reflect.DeepEqual(got, tc.wantRaws) || note != tc.note {
				t.Errorf("got %v %q, want %v %q", got, note, tc.wantRaws, tc.note)
			}
		})
	}
}

func TestPlanPnpmUpdate(t *testing.T) {
	// two-lines: a@1.0.0 and a@2.0.0 both depend on dep, on different
	// release lines; b@1.0.0 depends on dep 1.2.3 under an alias.
	const twoLines = `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      a:
        specifier: ^1.0.0
        version: 1.0.0
      dep:
        specifier: ^1.2.0
        version: 1.2.3

packages:

  a@1.0.0:
    resolution: {integrity: sha512-a}
  a@2.0.0:
    resolution: {integrity: sha512-b}
  dep@1.2.3:
    resolution: {integrity: sha512-c}
  dep@1.3.5:
    resolution: {integrity: sha512-d}
  dep@3.0.0:
    resolution: {integrity: sha512-e}

snapshots:

  a@1.0.0:
    dependencies:
      dep: 1.2.3
  a@2.0.0:
    dependencies:
      dep: 3.0.0
  dep@1.2.3: {}
  dep@1.3.5: {}
  dep@3.0.0: {}
  z@1.0.0:
    dependencies:
      dep: 1.3.5
`
	aliased := strings.Replace(twoLines, "  z@1.0.0:\n    dependencies:\n      dep: 1.3.5\n", "  z@1.0.0:\n    dependencies:\n      dep-old: dep@1.2.3\n", 1)
	cases := []struct {
		name      string
		lock      string
		pkg       string
		target    string
		action    string
		direct    []pnpmDirect
		overrides map[string]string
		moved     []string
		err       string
	}{
		{
			name: "transitive copies get a pin per parent", lock: pnpmWorkspaceLock, pkg: "dep", target: "1.2.4", action: "patch",
			overrides: map[string]string{"lib>dep": "1.2.4", "tool>dep": "1.2.4"}, moved: []string{"1.2.3"},
		},
		{
			// tool has lib as a peer, so its copy follows the projects' own.
			name: "direct dependency in two projects", lock: pnpmWorkspaceLock, pkg: "lib", target: "1.0.1", action: "patch",
			direct: []pnpmDirect{{".", "dependencies"}, {"packages/app", "devDependencies"}}, overrides: map[string]string{}, moved: []string{"1.0.0"},
		},
		{
			name: "a parent version on another major is left out", lock: twoLines, pkg: "dep", target: "1.2.4", action: "patch",
			direct: []pnpmDirect{{".", "dependencies"}}, overrides: map[string]string{"a@1.0.0>dep": "1.2.4"}, moved: []string{"1.2.3"},
		},
		{
			name: "a minor moves every older copy on the major", lock: twoLines, pkg: "dep", target: "1.4.0", action: "minor",
			direct: []pnpmDirect{{".", "dependencies"}}, overrides: map[string]string{"a@1.0.0>dep": "1.4.0", "z>dep": "1.4.0"}, moved: []string{"1.2.3", "1.3.5"},
		},
		{
			name: "a patch does not cross a minor", lock: twoLines, pkg: "dep", target: "1.3.6", action: "patch",
			overrides: map[string]string{"z>dep": "1.3.6"}, moved: []string{"1.3.5"},
		},
		{name: "already fixed", lock: twoLines, pkg: "dep", target: "1.2.3", action: "patch", err: "is not behind"},
		{name: "aliased copy", lock: aliased, pkg: "dep", target: "1.2.4", action: "patch", err: "alias dep-old"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := planPnpmUpdate(mustPnpmLock(t, tc.lock), tc.pkg, mustVersion(t, tc.target), tc.action)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(plan.direct, tc.direct) || !reflect.DeepEqual(plan.overrides, tc.overrides) || !reflect.DeepEqual(versionTexts(plan.moved), tc.moved) {
				t.Errorf("got %v %v %v", plan.direct, plan.overrides, versionTexts(plan.moved))
			}
		})
	}
}

func TestPnpmParentVersionSelector(t *testing.T) {
	// p@1.0.0 holds dep 1.2.3, p@2.0.0 holds dep 1.5.0: the name alone would
	// downgrade the newer copy, so the pin names the parent version.
	const lock = `lockfileVersion: '9.0'

importers:

  .: {}

packages:

  dep@1.2.3:
    resolution: {integrity: sha512-a}
  dep@1.5.0:
    resolution: {integrity: sha512-b}

snapshots:

  dep@1.2.3: {}
  dep@1.5.0: {}
  p@1.0.0:
    dependencies:
      dep: 1.2.3
  p@2.0.0:
    dependencies:
      dep: 1.5.0
  q@1.0.0(x@1.0.0):
    dependencies:
      dep: 1.2.3
  q@1.0.0(x@2.0.0):
    dependencies:
      dep: 1.5.0
`
	plan, err := planPnpmUpdate(mustPnpmLock(t, lock), "dep", mustVersion(t, "1.2.4"), "patch")
	if err == nil || !strings.Contains(err.Error(), "q@1.0.0>dep would also change another copy") {
		t.Fatalf("a peer variant on another line: %v %v", plan, err)
	}
	fixed := strings.Replace(lock, "  q@1.0.0(x@2.0.0):\n    dependencies:\n      dep: 1.5.0\n", "", 1)
	plan, err = planPnpmUpdate(mustPnpmLock(t, fixed), "dep", mustVersion(t, "1.2.4"), "patch")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"p@1.0.0>dep": "1.2.4", "q>dep": "1.2.4"}
	if !reflect.DeepEqual(plan.overrides, want) {
		t.Fatalf("got %v, want %v", plan.overrides, want)
	}
}

func TestOverrideTargets(t *testing.T) {
	cases := []struct {
		key  string
		want bool
	}{
		{"dep", true},
		{"dep@<1.2.4", true},
		{"dep@>=1.0.0 <1.2.4", true},
		{"parent>dep", true},
		{"parent@1>dep@^1", true},
		{"@scope/dep", false},
		{"dep>other", false},
		{"dep-extra", false},
		{"other", false},
	}
	for _, tc := range cases {
		if got := overrideTargets(tc.key, "dep"); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.key, got, tc.want)
		}
	}
	if !overrideTargets("p>@scope/dep@1", "@scope/dep") {
		t.Error("scoped package")
	}
}

func TestMergePnpmOverrides(t *testing.T) {
	moved := []version{mustVersion(t, "1.2.3")}
	cases := []struct {
		name     string
		existing map[string]string
		pins     map[string]string
		want     map[string]string
		err      string
	}{
		{"added next to others", map[string]string{"vite": "^7.3.8"}, map[string]string{"lib>dep": "1.2.4"}, map[string]string{"vite": "^7.3.8", "lib>dep": "1.2.4"}, ""},
		{"no existing overrides", nil, map[string]string{"lib>dep": "1.2.4"}, map[string]string{"lib>dep": "1.2.4"}, ""},
		{"a pin to a moved version is raised", map[string]string{"dep": "1.2.3"}, map[string]string{"lib>dep": "1.2.4"}, map[string]string{"dep": "1.2.4", "lib>dep": "1.2.4"}, ""},
		{"a higher pin is kept", map[string]string{"lib>dep": "1.2.9"}, map[string]string{"lib>dep": "1.2.4"}, map[string]string{"lib>dep": "1.2.9"}, ""},
		{"a range on the same key is refused", map[string]string{"lib>dep": "^1.0.0"}, map[string]string{"lib>dep": "1.2.4"}, nil, "already set to ^1.0.0"},
		{"a lower pin that is not moving is refused", map[string]string{"lib>dep": "1.1.0"}, map[string]string{"lib>dep": "1.2.4"}, nil, "already set to 1.1.0"},
		{"a range for the package stays", map[string]string{"dep": "^1.0.0"}, map[string]string{"lib>dep": "1.2.4"}, map[string]string{"dep": "^1.0.0", "lib>dep": "1.2.4"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergePnpmOverrides(tc.existing, tc.pins, "dep", mustVersion(t, "1.2.4"), moved)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v %v, want %q", got, err, tc.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestOverridesInWorkspace(t *testing.T) {
	cases := []struct {
		name      string
		manifest  map[string]any
		workspace bool
		pnpm      string
		want      bool
	}{
		{"workspace file and pnpm 10.5", map[string]any{}, true, "10.5.2", true},
		{"pnpm before 10.5", map[string]any{}, true, "10.4.1", false},
		{"pnpm 9", map[string]any{}, true, "9.15.0", false},
		{"no workspace file", map[string]any{}, false, "10.12.0", false},
		{"package.json has a pnpm field", map[string]any{"pnpm": map[string]any{"overrides": map[string]any{"vite": "^7"}}}, true, "10.5.2", false},
	}
	for _, tc := range cases {
		if got := overridesInWorkspace(tc.manifest, tc.workspace, mustVersion(t, tc.pnpm)); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestUpsertManifestOverrides(t *testing.T) {
	pins := map[string]string{"lib>dep": "1.2.4", "vite": "^7.3.8"}
	cases := []struct {
		name, text, want string
	}{
		{
			"existing overrides",
			"{\n  \"name\": \"x\",\n  \"pnpm\": {\n    \"overrides\": {\n      \"vite\": \"^7.3.8\"\n    },\n    \"onlyBuiltDependencies\": [\"esbuild\"]\n  }\n}\n",
			"{\n  \"name\": \"x\",\n  \"pnpm\": {\n    \"overrides\": {\n      \"lib>dep\": \"1.2.4\",\n      \"vite\": \"^7.3.8\"\n    },\n    \"onlyBuiltDependencies\": [\"esbuild\"]\n  }\n}\n",
		},
		{
			"pnpm field without overrides",
			"{\n  \"pnpm\": {\n    \"onlyBuiltDependencies\": [\"esbuild\"]\n  }\n}\n",
			"{\n  \"pnpm\": {\n    \"overrides\": {\n      \"lib>dep\": \"1.2.4\",\n      \"vite\": \"^7.3.8\"\n    },\n    \"onlyBuiltDependencies\": [\"esbuild\"]\n  }\n}\n",
		},
		{
			"no pnpm field",
			"{\n  \"name\": \"x\",\n  \"overrides\": {\"npm\": \"1\"}\n}\n",
			"{\n  \"name\": \"x\",\n  \"overrides\": {\"npm\": \"1\"},\n  \"pnpm\": {\n    \"overrides\": {\n      \"lib>dep\": \"1.2.4\",\n      \"vite\": \"^7.3.8\"\n    }\n  }\n}\n",
		},
		{
			"a nested pnpm key is not the field",
			"{\n  \"scripts\": {\"pnpm\": \"pnpm\"}\n}\n",
			"{\n  \"scripts\": {\"pnpm\": \"pnpm\"},\n  \"pnpm\": {\n    \"overrides\": {\n      \"lib>dep\": \"1.2.4\",\n      \"vite\": \"^7.3.8\"\n    }\n  }\n}\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := upsertManifestOverrides(tc.text, pins)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestUpsertWorkspaceOverrides(t *testing.T) {
	pins := map[string]string{"@scope/p>dep": "1.2.4", "vite": "^7.3.8"}
	const block = "overrides:\n  '@scope/p>dep': 1.2.4\n  vite: ^7.3.8\n"
	cases := []struct {
		name, text, want string
	}{
		{"appended", "packages:\n  - ./\n  - examples/web", "packages:\n  - ./\n  - examples/web\n" + block},
		{
			"replaced in place",
			"# workspace\npackages:\n  - ./\noverrides:\n  vite: ^7.3.8 # keep\n\n# built\nonlyBuiltDependencies:\n  - esbuild\n",
			"# workspace\npackages:\n  - ./\n" + block + "\n# built\nonlyBuiltDependencies:\n  - esbuild\n",
		},
		{"flow style value at the end", "packages: ['./']\noverrides: {vite: ^7.3.8}\n", "packages: ['./']\n" + block},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := upsertWorkspaceOverrides(tc.text, pins)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
			read, err := workspaceOverrides(got)
			if err != nil || !reflect.DeepEqual(read, pins) {
				t.Errorf("read back %v %v", read, err)
			}
		})
	}
}

func TestWorkspaceOverridesThatCannotBeRewritten(t *testing.T) {
	pins := map[string]string{"dep": "1.2.4"}
	cases := []struct {
		name, text, err string
	}{
		{"flow style root", "{packages: ['apps/*'], overrides: {vite: '^7'}}\n", "flow style"},
		{"indented root", "  packages:\n    - ./\n", "indented root"},
		{"anchor used by another key", "overrides:\n  dep: &shared 1.2.3\ncatalog:\n  dep: *shared\n", "without breaking it"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := upsertWorkspaceOverrides(tc.text, pins); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestSetDependencySpec(t *testing.T) {
	text := "{\n  \"dependencies\": {\n    \"b\": \"1.0.0\",\n    \"a\": \"^1.0.0\"\n  },\n  \"devDependencies\": {\"a\": \"~1.0.0\"}\n}\n"
	got, err := setDependencySpec(text, "devDependencies", "a", "~1.0.1")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(text, `"a": "~1.0.0"`, `"a": "~1.0.1"`, 1)
	if got != want {
		t.Fatalf("got\n%s", got)
	}
	if _, err := setDependencySpec(text, "optionalDependencies", "a", "1"); err == nil {
		t.Fatal("a missing section is refused")
	}
}

func TestImporterDir(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for _, dir := range []string{"examples/web", "linked-manifest"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{root, filepath.Join(root, "examples/web"), outside} {
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A project, or only its manifest, that links outside the checkout.
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "package.json"), filepath.Join(root, "linked-manifest", "package.json")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{".": true, "examples/web": true, "../other": false, "/etc": false, "linked": false, "linked-manifest": false, "missing": false}
	for importer, ok := range cases {
		_, err := importerDir(root, root, importer)
		if (err == nil) != ok {
			t.Errorf("%s: %v", importer, err)
		}
	}
}

func TestVerifyPnpmEdges(t *testing.T) {
	before := pnpmWorkspaceLock
	fixed := strings.NewReplacer(
		"  dep@1.2.3:\n    resolution: {integrity: sha512-a}", "  dep@1.2.4:\n    resolution: {integrity: sha512-a}",
		"  dep@1.2.3: {}", "  dep@1.2.4: {}",
		"      dep: 1.2.3", "      dep: 1.2.4",
	).Replace(before)
	cases := []struct {
		name  string
		after string
		err   string
	}{
		{"every copy moved", fixed, ""},
		{"target missing", before, "dep 1.2.4 is not in the lockfile"},
		{"moved copy left", fixed + "\n  dep@1.2.3: {}\n", "dep 1.2.3 is still in the lockfile"},
		{"unrelated copy removed", strings.NewReplacer("  dep@2.0.0:\n    resolution: {integrity: sha512-b}\n", "", "  dep@2.0.0: {}\n", "").Replace(fixed), "dep 2.0.0 was removed"},
		{"an unmoved parent changed", strings.Replace(fixed, "      dep: 2.0.0", "      dep: 1.2.4", 1), "old@1.0.0 resolves dep to dep@1.2.4, not dep@2.0.0"},
		{"a parent lost the dependency", strings.Replace(fixed, "  lib@1.0.0:\n    dependencies:\n      dep: 1.2.4\n", "  lib@1.0.0: {}\n", 1), "lib@1.0.0 resolves dep to nothing, not dep@1.2.4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, tc.after), "dep", mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")})
			if tc.err == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("got %v, want %q", err, tc.err)
			}
		})
	}
}

func TestVerifyPnpmOverrides(t *testing.T) {
	lock := mustPnpmLock(t, pnpmWorkspaceLock)
	if err := verifyPnpmOverrides(lock, map[string]string{"vite": "^7.3.8"}); err != nil {
		t.Fatal(err)
	}
	if err := verifyPnpmOverrides(lock, map[string]string{"lib>dep": "1.2.4"}); err == nil {
		t.Fatal("an override pnpm did not read is an error")
	}
}

func TestPnpmBumpLabels(t *testing.T) {
	cases := []struct {
		directories []string
		title       string
	}{
		{[]string{"."}, "build(deps): bump @scope/dep from 1.2.3 to 1.2.4"},
		{[]string{"web"}, "build(deps): bump @scope/dep from 1.2.3 to 1.2.4 in /web"},
		{[]string{".", "web"}, "build(deps): bump @scope/dep from 1.2.3 to 1.2.4"},
	}
	for _, tc := range cases {
		item := bump{ecosystem: "pnpm", name: "@scope/dep", current: mustVersion(t, "1.2.3"), target: mustVersion(t, "1.2.4"), action: "patch", directories: tc.directories, vulnIDs: []string{"GHSA-1"}}
		if got := item.title(); got != tc.title {
			t.Errorf("title: got %q, want %q", got, tc.title)
		}
		if item.branch() != "security-fix/pnpm/scope-dep-1.2.4" || item.ecosystemLabel() != "npm" {
			t.Errorf("branch %s label %s", item.branch(), item.ecosystemLabel())
		}
		body := item.body()
		if !strings.HasPrefix(body, markerPatch+"\n") || !strings.Contains(body, "Ecosystem: npm\nPackage: @scope/dep\n") {
			t.Errorf("body:\n%s", body)
		}
		// refresh.go matches the bot's own pull request by its header.
		pr := pullRequest{Number: 1, HeadRefName: item.branch(), Body: body}
		if !samePackage(pr, item) || !covers(item, pr, map[string]bool{"GHSA-1": true}) {
			t.Errorf("refresh does not match the pnpm fix for %v", tc.directories)
		}
		if found, ok := neededFor(pr, []bump{item}); !ok || found.key() != item.key() {
			t.Errorf("neededFor: %v %v", found, ok)
		}
	}
}

func TestPeerVariantFollowsTheMovedCopy(t *testing.T) {
	// db has dep as a peer: its variant for dep 1.2.3 goes away with that
	// copy, and the new dep pulls in a newer db for dep 1.2.4.
	const before = `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      dep:
        specifier: ^1.2.0
        version: 1.2.3

packages:

  dep@1.2.3:
    resolution: {integrity: sha512-a}
  db@1.0.0:
    resolution: {integrity: sha512-b}
    peerDependencies:
      dep: ^1.2.0

snapshots:

  dep@1.2.3:
    dependencies:
      db: 1.0.0(dep@1.2.3)
  db@1.0.0(dep@1.2.3):
    dependencies:
      dep: 1.2.3
`
	const after = `lockfileVersion: '9.0'

importers:

  .:
    dependencies:
      dep:
        specifier: ^1.2.4
        version: 1.2.4

packages:

  dep@1.2.4:
    resolution: {integrity: sha512-c}
  db@1.1.0:
    resolution: {integrity: sha512-d}
    peerDependencies:
      dep: ^1.2.0

snapshots:

  dep@1.2.4:
    dependencies:
      db: 1.1.0(dep@1.2.4)
  db@1.1.0(dep@1.2.4):
    dependencies:
      dep: 1.2.4
`
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	plan, err := planPnpmUpdate(mustPnpmLock(t, before), "dep", target, "patch")
	if err != nil || len(plan.overrides) != 0 || !reflect.DeepEqual(plan.direct, []pnpmDirect{{".", "dependencies"}}) {
		t.Fatalf("the peer variant is not pinned: %+v %v", plan, err)
	}
	if err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, after), "dep", target, moved); err != nil {
		t.Fatal(err)
	}
	// A package the project still uses has to keep its copy: the variant
	// may only go once nothing points at it.
	used := strings.Replace(before, "        version: 1.2.3\n", "        version: 1.2.3\n      db:\n        specifier: 1.0.0\n        version: 1.0.0(dep@1.2.3)\n", 1)
	if err := verifyPnpmEdges(mustPnpmLock(t, used), mustPnpmLock(t, after), "dep", target, moved); err == nil || !strings.Contains(err.Error(), "importer . dependencies resolves db to nothing, not db@1.0.0(dep@1.2.4)") {
		t.Fatalf("got %v", err)
	}
}

// pnpmLock9 builds a lockfile 9 with one root project depending on deps, the
// packages listed (key: peer names), and the snapshots given as YAML.
func pnpmLock9(rootDeps, packages, snapshots string) string {
	return "lockfileVersion: '9.0'\n\nimporters:\n\n  .:\n" + rootDeps + "\npackages:\n\n" + packages + "\nsnapshots:\n\n" + snapshots
}

func TestPnpmReviewedEdgeCases(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	const depPackages = "  dep@1.2.3:\n    resolution: {integrity: a}\n  dep@2.0.0:\n    resolution: {integrity: b}\n"
	t.Run("a nested peer is not the parent's own peer", func(t *testing.T) {
		lock := pnpmLock9("    {}\n", depPackages+"  x@1.0.0:\n    resolution: {integrity: c}\n",
			"  dep@1.2.3: {}\n  dep@2.0.0: {}\n  x@1.0.0(plugin@2.0.0(dep@1.2.3)):\n    dependencies:\n      dep: 1.2.3\n")
		plan, err := planPnpmUpdate(mustPnpmLock(t, lock), "dep", target, "patch")
		if err != nil || !reflect.DeepEqual(plan.overrides, map[string]string{"x>dep": "1.2.4"}) {
			t.Fatalf("got %v %v", plan.overrides, err)
		}
	})
	t.Run("a fork or a prerelease under the name is not pinned", func(t *testing.T) {
		snapshots := "  dep@1.2.3: {}\n  dep@2.0.0: {}\n  p@1.0.0:\n    dependencies:\n      dep: 1.2.3\n  p@2.0.0:\n    dependencies:\n      dep: fork@1.0.0\n  p@3.0.0:\n    dependencies:\n      dep: 1.3.0-beta.1\n"
		plan, err := planPnpmUpdate(mustPnpmLock(t, pnpmLock9("    {}\n", depPackages, snapshots)), "dep", target, "patch")
		if err != nil || !reflect.DeepEqual(plan.overrides, map[string]string{"p@1.0.0>dep": "1.2.4"}) {
			t.Fatalf("got %v %v", plan.overrides, err)
		}
		same := strings.Replace(snapshots, "  p@2.0.0:\n    dependencies:\n      dep: fork@1.0.0\n", "  p@1.0.0(x@1.0.0):\n    dependencies:\n      dep: fork@1.0.0\n", 1)
		if _, err := planPnpmUpdate(mustPnpmLock(t, pnpmLock9("    {}\n", depPackages, same)), "dep", target, "patch"); err == nil {
			t.Fatal("a pin that would replace a fork is refused")
		}
	})
	t.Run("a parent that is not a release still counts", func(t *testing.T) {
		lock := pnpmLock9("    devDependencies:\n      dep:\n        specifier: 1.2.3\n        version: 1.2.3\n", depPackages,
			"  dep@1.2.3: {}\n  dep@2.0.0: {}\n  local@file:../local:\n    dependencies:\n      dep: 1.2.3\n")
		parsed := mustPnpmLock(t, lock)
		if parsed.devOnly("dep", mustVersion(t, "1.2.3")) {
			t.Fatal("a copy a local package uses is not dev-only")
		}
		if _, err := planPnpmUpdate(parsed, "dep", target, "patch"); err != nil {
			t.Fatalf("the name selects the local parent: %v", err)
		}
	})
	t.Run("peer contexts are compared one by one", func(t *testing.T) {
		packages := depPackages + "  dep@1.2.4:\n    resolution: {integrity: d}\n"
		before := pnpmLock9("    {}\n", packages, "  dep@1.2.3: {}\n  dep@2.0.0: {}\n  p@1.0.0(x@1.0.0):\n    dependencies:\n      dep: 1.2.3\n  p@1.0.0(x@2.0.0):\n    dependencies:\n      dep: 2.0.0\n")
		good := pnpmLock9("    {}\n", strings.Replace(packages, "  dep@1.2.3:\n    resolution: {integrity: a}\n", "", 1), "  dep@1.2.4: {}\n  dep@2.0.0: {}\n  p@1.0.0(x@1.0.0):\n    dependencies:\n      dep: 1.2.4\n  p@1.0.0(x@2.0.0):\n    dependencies:\n      dep: 2.0.0\n")
		swapped := strings.NewReplacer("(x@1.0.0):\n    dependencies:\n      dep: 1.2.4", "(x@1.0.0):\n    dependencies:\n      dep: 2.0.0", "(x@2.0.0):\n    dependencies:\n      dep: 2.0.0", "(x@2.0.0):\n    dependencies:\n      dep: 1.2.4").Replace(good)
		if err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, good), "dep", target, moved); err != nil {
			t.Fatal(err)
		}
		if err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, swapped), "dep", target, moved); err == nil {
			t.Fatal("swapped resolutions pass")
		}
	})
	t.Run("a prerelease of the package is not removed", func(t *testing.T) {
		before := pnpmLock9("    {}\n", depPackages+"  dep@3.0.0-rc.1:\n    resolution: {integrity: e}\n", "  dep@1.2.3: {}\n  dep@2.0.0: {}\n  dep@3.0.0-rc.1: {}\n")
		after := pnpmLock9("    {}\n", "  dep@1.2.4:\n    resolution: {integrity: d}\n  dep@2.0.0:\n    resolution: {integrity: b}\n", "  dep@1.2.4: {}\n  dep@2.0.0: {}\n")
		if err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, after), "dep", target, moved); err == nil || !strings.Contains(err.Error(), "3.0.0-rc.1 was removed") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestPnpmFindingsThePlannerRefuses(t *testing.T) {
	const manifest = `{"packageManager": "pnpm@10.5.2"}`
	message := "Package: dep\nInstalled Version: 1.2.3\nFixed Version: 1.2.4\n"
	aliased := pnpmLock9("    dependencies:\n      dep-old:\n        specifier: npm:dep@1.2.3\n        version: dep@1.2.3\n",
		"  dep@1.2.3:\n    resolution: {integrity: a}\n", "  dep@1.2.3: {}\n")
	transitive := pnpmLock9("    {}\n", "  dep@1.2.3:\n    resolution: {integrity: a}\n  p@1.0.0:\n    resolution: {integrity: p}\n",
		"  dep@1.2.3: {}\n  p@1.0.0:\n    dependencies:\n      dep: 1.2.3\n")
	cases := []struct {
		name, lock, manifest, pnpmfile, note string
	}{
		{"pnpmfile in the project", pnpmWorkspaceLock, manifest, ".pnpmfile.cjs", attentionPrefix + "CVE-1: . uses a pnpmfile, which the bot does not run"},
		{"pnpmfile in the lockfile", "pnpmfileChecksum: abc\n" + pnpmWorkspaceLock, manifest, "", attentionPrefix + "CVE-1: . uses a pnpmfile, which the bot does not run"},
		{"installed under an alias", aliased, manifest, "", attentionPrefix + "dep 1.2.3: the bot cannot update it: dep is installed under the alias dep-old"},
		{
			"an override the fix needs is set to a range", transitive,
			`{"packageManager": "pnpm@10.5.2", "pnpm": {"overrides": {"p>dep": "^1.2.0"}}}`, "",
			attentionPrefix + "dep 1.2.3: the bot cannot update it: the override p>dep is already set to ^1.2.0",
		},
		{
			"a workspace file the bot cannot rewrite", transitive, manifest, "",
			attentionPrefix + "dep 1.2.3: the bot cannot update it: pnpm-workspace.yaml is written in flow style",
		},
		{"a digest the bot cannot check", transitive, `{"packageManager": "pnpm@10.5.2+md5.abc"}`, "", attentionPrefix + "CVE-1: ./package.json pins pnpm with a digest the bot cannot check"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writePnpmRepo(t, ".", tc.lock, tc.manifest)
			if strings.Contains(tc.note, "flow style") {
				if err := os.WriteFile(filepath.Join(root, "pnpm-workspace.yaml"), []byte("{packages: ['./']}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.pnpmfile != "" {
				if err := os.WriteFile(filepath.Join(root, tc.pnpmfile), []byte("module.exports = {}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			raws, note := rawsFromTrivy(message, "pnpm-lock.yaml", "CVE-1", nil, root, nil)
			if len(raws) != 0 || note != tc.note {
				t.Fatalf("got %v %q", raws, note)
			}
		})
	}
}

func TestExistingPinIsRaisedBeforeADirectUpdate(t *testing.T) {
	cases := []struct {
		name, manifest, workspace, pnpm string
		path, want                      string
		changed                         bool
	}{
		{
			name:     "a pin to the moving version is raised",
			manifest: "{\n  \"packageManager\": \"pnpm@10.5.2\",\n  \"pnpm\": {\n    \"overrides\": {\n      \"dep\": \"1.2.3\"\n    }\n  }\n}\n",
			pnpm:     "10.5.2", path: "package.json", changed: true,
			want: "{\n  \"packageManager\": \"pnpm@10.5.2\",\n  \"pnpm\": {\n    \"overrides\": {\n      \"dep\": \"1.2.4\"\n    }\n  }\n}\n",
		},
		{
			name: "nothing to change is not written", manifest: "{\n  \"pnpm\": {\"overrides\": {\"vite\": \"^7\"}}\n}\n",
			pnpm: "10.5.2", path: "package.json", want: "{\n  \"pnpm\": {\"overrides\": {\"vite\": \"^7\"}}\n}\n",
		},
		{
			name: "the workspace file pnpm reads", manifest: "{}\n", workspace: "packages:\n  - ./\noverrides:\n  dep: 1.2.3\n",
			pnpm: "10.5.2", path: "pnpm-workspace.yaml", changed: true, want: "packages:\n  - ./\noverrides:\n  dep: 1.2.4\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writePnpmRepo(t, ".", pnpmWorkspaceLock, tc.manifest)
			if tc.workspace != "" {
				if err := os.WriteFile(filepath.Join(root, "pnpm-workspace.yaml"), []byte(tc.workspace), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(filepath.Join(root, tc.path))
			plan := pnpmPlan{direct: []pnpmDirect{{".", "dependencies"}}, overrides: map[string]string{}, moved: []version{mustVersion(t, "1.2.3")}}
			pins, err := writePnpmOverrides(root, root, mustVersion(t, tc.pnpm), "dep", mustVersion(t, "1.2.4"), plan)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(filepath.Join(root, tc.path))
			if string(got) != tc.want || (string(before) != string(got)) != tc.changed {
				t.Fatalf("got\n%s\npins %v", got, pins)
			}
		})
	}
}

func TestRetainedPeerConsumerIsVerified(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	packages := func(versions ...string) string {
		out := "  tool@3.0.0:\n    resolution: {integrity: t}\n    peerDependencies:\n      dep: '*'\n"
		for _, v := range versions {
			out += "  dep@" + v + ":\n    resolution: {integrity: " + v + "}\n"
		}
		return out
	}
	const keep = "  p@1.0.0:\n    dependencies:\n      dep: 1.2.4\n"
	const uses = "    dependencies:\n      tool:\n        specifier: 3.0.0\n        version: 3.0.0(dep@1.2.4)\n"
	before := pnpmLock9(uses, packages("1.2.3", "1.2.4", "2.0.0"),
		"  dep@1.2.3: {}\n  dep@1.2.4: {}\n  dep@2.0.0: {}\n"+keep+
			"  q@1.0.0:\n    dependencies:\n      dep: 1.2.3\n"+
			"  tool@3.0.0(dep@1.2.3):\n    dependencies:\n      dep: 1.2.3\n"+
			"  tool@3.0.0(dep@1.2.4):\n    dependencies:\n      dep: 1.2.4\n")
	cases := []struct {
		name, uses, snapshots string
		ok                    bool
	}{
		{"the moved variant merges into the target's", "3.0.0(dep@1.2.4)", keep + "  q@1.0.0:\n    dependencies:\n      dep: 1.2.4\n  tool@3.0.0(dep@1.2.4):\n    dependencies:\n      dep: 1.2.4\n", true},
		{"a retained consumer switches to another version", "3.0.0(dep@2.0.0)", keep + "  q@1.0.0:\n    dependencies:\n      dep: 1.2.4\n  tool@3.0.0(dep@2.0.0):\n    dependencies:\n      dep: 2.0.0\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			after := pnpmLock9(strings.Replace(uses, "3.0.0(dep@1.2.4)", tc.uses, 1), packages("1.2.4", "2.0.0"), "  dep@1.2.4: {}\n  dep@2.0.0: {}\n"+tc.snapshots)
			err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, after), "dep", target, moved)
			if (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestPnpmManagerDigest(t *testing.T) {
	tarball := []byte("pnpm tarball")
	sum := sha512.Sum512(tarball)
	good := hex.EncodeToString(sum[:])
	cases := []struct {
		name, spec  string
		ok, matches bool
	}{
		{"no digest", "pnpm@10.5.2", true, true},
		{"matching sha512", "pnpm@10.5.2+sha512." + good, true, true},
		{"other sha512", "pnpm@10.5.2+sha512." + strings.Repeat("0", 128), true, false},
		{"unknown algorithm", "pnpm@10.5.2+md5." + strings.Repeat("0", 32), false, false},
		{"short digest", "pnpm@10.5.2+sha512.abc", false, false},
		{"upper case", "pnpm@10.5.2+sha512." + strings.ToUpper(good), false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			digest, err := pnpmManagerDigest(map[string]any{"packageManager": tc.spec})
			if (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
			if err == nil && (digest.check(tarball) == nil) != tc.matches {
				t.Fatalf("check got %v", digest.check(tarball))
			}
		})
	}
}

func TestOnlyChanged(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for _, name := range []string{"pnpm-lock.yaml", "package.json", "apps/web/pnpm-lock.yaml"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	start, err := changedFiles(root)
	if err != nil || len(start) != 0 {
		t.Fatalf("got %v %v", start, err)
	}
	rootLock, err := plannedFiles(root, []string{filepath.Join(root, "pnpm-lock.yaml")})
	if err != nil || !reflect.DeepEqual(rootLock, map[string]string{"pnpm-lock.yaml": "file"}) {
		t.Fatalf("got %v %v", rootLock, err)
	}
	write("pnpm-lock.yaml", "b\n")
	if err := onlyChanged(root, start, rootLock); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "pnpm-lock.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := onlyChanged(root, start, rootLock); err == nil || !strings.Contains(err.Error(), "type or mode of pnpm-lock.yaml") {
		t.Fatalf("an executable bit on a planned file: got %v", err)
	}
	if err := os.Chmod(filepath.Join(root, "pnpm-lock.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	write("package.json", "b\n")
	if err := onlyChanged(root, start, rootLock); err == nil || !strings.Contains(err.Error(), "package.json") {
		t.Fatalf("the root manifest is not planned: got %v", err)
	}
	write("package.json", "a\n")
	// A second project starts from the first one's verified changes.
	second, err := changedFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	webLock, err := plannedFiles(root, []string{filepath.Join(root, "apps/web/pnpm-lock.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	write("apps/web/pnpm-lock.yaml", "b\n")
	if err := onlyChanged(root, second, webLock); err != nil {
		t.Fatalf("the first project's changes are kept: %v", err)
	}
	write("pnpm-lock.yaml", "c\n")
	if err := onlyChanged(root, second, webLock); err == nil || !strings.Contains(err.Error(), "pnpm-lock.yaml") {
		t.Fatalf("a later run altered a verified file: got %v", err)
	}
	write("pnpm-lock.yaml", "a\n")
	if err := onlyChanged(root, second, webLock); err == nil {
		t.Fatal("a later run reverted a verified file")
	}
	write("pnpm-lock.yaml", "b\n")
	// The same contents behind a symlink, or with another mode, are changes.
	if err := os.Chmod(filepath.Join(root, "pnpm-lock.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := onlyChanged(root, second, webLock); err == nil {
		t.Fatal("a later run changed the mode of a verified file")
	}
	if err := os.Remove(filepath.Join(root, "pnpm-lock.yaml")); err != nil {
		t.Fatal(err)
	}
	write("copy", "b\n")
	if err := os.Symlink("copy", filepath.Join(root, "pnpm-lock.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := onlyChanged(root, second, webLock); err == nil {
		t.Fatal("a later run replaced a verified file with a symlink")
	}
	if _, err := plannedFiles(root, []string{filepath.Join(root, "pnpm-lock.yaml")}); err == nil {
		t.Fatal("a symlink is not a file the fix can plan to write")
	}
}

func TestVerifyFullSnapshotReferences(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	pkgs := func(versions ...string) string {
		out := "  plugin@1.0.0:\n    resolution: {integrity: p}\n    peerDependencies:\n      dep: '*'\n  other@2.0.0:\n    resolution: {integrity: o}\n    peerDependencies:\n      plugin: '*'\n"
		for _, v := range versions {
			out += "  dep@" + v + ":\n    resolution: {integrity: " + v + "}\n"
		}
		return out
	}
	importer := func(plugin, other string) string {
		return "    dependencies:\n      plugin:\n        specifier: 1.0.0\n        version: " + plugin + "\n      other:\n        specifier: 2.0.0\n        version: " + other + "\n"
	}
	before := pnpmLock9(importer("1.0.0(dep@1.2.3)", "2.0.0(plugin@1.0.0(dep@1.2.3))"), pkgs("1.2.3", "2.0.0"),
		"  dep@1.2.3: {}\n  dep@2.0.0: {}\n  plugin@1.0.0(dep@1.2.3):\n    dependencies:\n      dep: 1.2.3\n  other@2.0.0(plugin@1.0.0(dep@1.2.3)):\n    dependencies:\n      plugin: 1.0.0(dep@1.2.3)\n")
	good := pnpmLock9(importer("1.0.0(dep@1.2.4)", "2.0.0(plugin@1.0.0(dep@1.2.4))"), pkgs("1.2.4", "2.0.0"),
		"  dep@1.2.4: {}\n  dep@2.0.0: {}\n  plugin@1.0.0(dep@1.2.4):\n    dependencies:\n      dep: 1.2.4\n  other@2.0.0(plugin@1.0.0(dep@1.2.4)):\n    dependencies:\n      plugin: 1.0.0(dep@1.2.4)\n")
	cases := []struct {
		name, after, err string
	}{
		{"every reference renamed to the target", good, ""},
		{
			"a surviving consumer switches its peer to another copy",
			strings.ReplaceAll(good, "plugin@1.0.0(dep@1.2.4)", "plugin@1.0.0(dep@2.0.0)") + "  plugin@1.0.0(dep@1.2.4):\n    dependencies:\n      dep: 1.2.4\n",
			"resolves",
		},
		{
			"an unrelated reference changes its peers",
			strings.Replace(good, "      plugin: 1.0.0(dep@1.2.4)\n", "      plugin: 1.0.0(dep@2.0.0)\n", 1),
			"other@2.0.0(plugin@1.0.0(dep@1.2.4)) resolves plugin to plugin@1.0.0(dep@2.0.0), not plugin@1.0.0(dep@1.2.4)",
		},
		{
			"another affected copy is added",
			strings.Replace(good, "  dep@2.0.0:\n    resolution", "  dep@1.0.0:\n    resolution: {integrity: x}\n  dep@2.0.0:\n    resolution", 1),
			"dep 1.0.0 was added to the lockfile",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyPnpmEdges(mustPnpmLock(t, before), mustPnpmLock(t, tc.after), "dep", target, moved)
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("got %v, want %q", err, tc.err)
			}
		})
	}
}

func TestPnpmRenamer(t *testing.T) {
	rename := pnpmRenamer("dep", mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")})
	cases := map[string]string{
		"dep@1.2.3":                     "dep@1.2.4",
		"dep@1.2.3(p@1.0.0)":            "dep@1.2.4(p@1.0.0)",
		"x@1.0.0(dep@1.2.3)(dep@1.2.3)": "x@1.0.0(dep@1.2.4)(dep@1.2.4)",
		"x@1.0.0(p@2.0.0(dep@1.2.3))":   "x@1.0.0(p@2.0.0(dep@1.2.4))",
		"x@1.0.0(dep@1.2.30)":           "x@1.0.0(dep@1.2.30)",
		"x@1.0.0(other-dep@1.2.3)":      "x@1.0.0(other-dep@1.2.3)",
		"importer . dependencies":       "importer . dependencies",
		"dep@1.2.3-rc.1":                "dep@1.2.3-rc.1",
	}
	for in, want := range cases {
		if got := rename(in); got != want {
			t.Errorf("rename(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestRetainedConsumerKeepsItsFullReference(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	const packages = "  dep@1.2.4:\n    resolution: {integrity: d}\n    peerDependencies:\n      peer: '*'\n"
	lock := func(keep, moving string) string {
		return pnpmLock9("    {}\n", packages, "  a@1.0.0:\n    dependencies:\n      dep: "+keep+"\n  b@1.0.0:\n    dependencies:\n      dep: "+moving+"\n")
	}
	before := mustPnpmLock(t, strings.Replace(lock("1.2.4(peer@1.0.0)", "1.2.3(peer@1.0.0)"), packages, packages+"  dep@1.2.3:\n    resolution: {integrity: c}\n", 1))
	cases := []struct {
		name, keep, moving string
		ok                 bool
	}{
		{"unchanged", "1.2.4(peer@1.0.0)", "1.2.4(peer@1.0.0)", true},
		{"the moved consumer gets the target's peers", "1.2.4(peer@1.0.0)", "1.2.4(peer@2.0.0)", true},
		{"the retained consumer is rebound", "1.2.4(peer@2.0.0)", "1.2.4(peer@1.0.0)", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyPnpmEdges(before, mustPnpmLock(t, lock(tc.keep, tc.moving)), "dep", target, moved)
			if (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestOverridesAreNotWrittenThroughASymlink(t *testing.T) {
	cases := []struct {
		name, manifest, link, pnpm string
	}{
		{"package.json", "{\n  \"pnpm\": {\"overrides\": {\"dep\": \"1.2.3\"}}\n}\n", "package.json", "10.5.2"},
		{"pnpm-workspace.yaml", "{}\n", "pnpm-workspace.yaml", "10.5.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writePnpmRepo(t, ".", pnpmWorkspaceLock, tc.manifest)
			contents := tc.manifest
			if tc.link == "pnpm-workspace.yaml" {
				contents = "overrides:\n  dep: 1.2.3\n"
			}
			// An ignored file inside the checkout, reached by a link.
			target := filepath.Join(root, "ignored")
			if err := os.WriteFile(target, []byte(contents), 0o644); err != nil {
				t.Fatal(err)
			}
			os.Remove(filepath.Join(root, tc.link))
			if err := os.Symlink("ignored", filepath.Join(root, tc.link)); err != nil {
				t.Fatal(err)
			}
			plan := pnpmPlan{overrides: map[string]string{}, moved: []version{mustVersion(t, "1.2.3")}}
			_, err := writePnpmOverrides(root, root, mustVersion(t, tc.pnpm), "dep", mustVersion(t, "1.2.4"), plan)
			if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
				t.Fatalf("got %v", err)
			}
			if got, _ := os.ReadFile(target); string(got) != contents {
				t.Fatalf("the link target was written:\n%s", got)
			}
		})
	}
}

func TestPlanningRefusesLinkedFiles(t *testing.T) {
	const manifest = `{"packageManager": "pnpm@10.5.2"}`
	message := "Package: dep\nInstalled Version: 1.2.3\nFixed Version: 1.2.4\n"
	transitive := pnpmLock9("    {}\n", "  dep@1.2.3:\n    resolution: {integrity: a}\n  p@1.0.0:\n    resolution: {integrity: p}\n",
		"  dep@1.2.3: {}\n  p@1.0.0:\n    dependencies:\n      dep: 1.2.3\n")
	direct := "lockfileVersion: '9.0'\n\nimporters:\n\n  .: {}\n\n  apps/web:\n    dependencies:\n      dep:\n        specifier: 1.2.3\n        version: 1.2.3\n\npackages:\n\n  dep@1.2.3:\n    resolution: {integrity: a}\n\nsnapshots:\n\n  dep@1.2.3: {}\n"
	cases := []struct {
		name, lock string
		// link is replaced by a symlink to its copy, outside the checkout
		// or beside it.
		link    string
		outside bool
		note    string
	}{
		{"lockfile linked outside", transitive, "pnpm-lock.yaml", true, attentionPrefix + "CVE-1: pnpm-lock.yaml is not a regular file"},
		{"manifest linked outside", transitive, "package.json", true, attentionPrefix + "CVE-1: package.json is not a regular file"},
		{"workspace file linked inside", transitive, "pnpm-workspace.yaml", false, attentionPrefix + "dep 1.2.3: the bot cannot update it: pnpm-workspace.yaml is not a regular file"},
		{"project manifest linked inside", direct, "apps/web/package.json", false, attentionPrefix + "dep 1.2.3: the bot cannot update it: apps/web/package.json is not a regular file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writePnpmRepo(t, ".", tc.lock, manifest)
			path := filepath.Join(root, filepath.FromSlash(tc.link))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			contents, err := os.ReadFile(path)
			if err != nil {
				contents = []byte("{}\n")
				if strings.HasSuffix(tc.link, ".yaml") {
					contents = []byte("packages:\n  - apps/*\n")
				}
			}
			os.Remove(path)
			target := filepath.Join(root, "copy")
			if tc.outside {
				target = filepath.Join(t.TempDir(), "copy")
			}
			if err := os.WriteFile(target, contents, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			raws, note := rawsFromTrivy(message, "pnpm-lock.yaml", "CVE-1", nil, root, nil)
			if len(raws) != 0 || note != tc.note {
				t.Fatalf("got %v %q", raws, note)
			}
		})
	}
}

func TestUnrelatedPackageMayUseAnotherInstalledCopy(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	packages := func(dep string, extra ...string) string {
		out := "  dep@" + dep + ":\n    resolution: {integrity: d}\n  x@1.0.0:\n    resolution: {integrity: x}\n"
		for _, key := range append([]string{"lib@7.0.0", "lib@7.1.0", "leaf@1.0.0", "peer@1.0.0", "peer@2.0.0"}, extra...) {
			out += "  " + key + ":\n    resolution: {integrity: i}\n"
		}
		return out
	}
	// libDeps are the dependencies of the snapshot x uses after the fix.
	libDeps := ""
	snapshots := func(dep, lib string) string {
		out := "  dep@" + dep + ": {}\n  p@1.0.0:\n    dependencies:\n      dep: " + dep + "\n  x@1.0.0:\n    dependencies:\n      lib: " + lib + "\n"
		for _, key := range []string{"lib@7.0.0(peer@1.0.0)", "lib@7.1.0(peer@1.0.0)", "leaf@1.0.0", "peer@1.0.0", "peer@2.0.0"} {
			out += "  " + key + ": {}\n"
		}
		if key := "lib@" + lib; libDeps != "" || !strings.Contains(out, "  "+key+": {}\n") {
			out = strings.Replace(out, "  "+key+": {}\n", "", 1) + "  " + key + ":" + map[bool]string{true: " {}\n", false: "\n    dependencies:\n" + libDeps}[libDeps == ""]
		}
		return out
	}
	before := mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.3"), snapshots("1.2.3", "7.0.0(peer@1.0.0)")))
	cases := []struct {
		name, lib, deps string
		extra           []string
		ok              bool
	}{
		{"unchanged", "7.0.0(peer@1.0.0)", "", nil, true},
		{"another installed copy", "7.1.0(peer@1.0.0)", "", nil, true},
		{"a new snapshot of installed versions", "7.0.0(peer@2.0.0)", "      leaf: 1.0.0\n      peer: 2.0.0\n", nil, true},
		{"a new snapshot that brings in a new version", "7.0.0(peer@2.0.0)", "      leaf: 2.0.0\n", []string{"leaf@2.0.0"}, false},
		{"a new snapshot that uses the bumped package", "7.0.0(peer@2.0.0)", "      dep: 1.2.4\n", nil, false},
		{"a version the fix adds", "7.2.0(peer@1.0.0)", "", []string{"lib@7.2.0"}, false},
		{"a peer version the fix adds", "7.0.0(peer@3.0.0)", "", []string{"peer@3.0.0"}, false},
		{"another package", "other@7.0.0", "", []string{"other@7.0.0"}, false},
		{"bound to the bumped package", "7.0.0(dep@1.2.4)", "", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			libDeps = tc.deps
			defer func() { libDeps = "" }()
			after := mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.4", tc.extra...), snapshots("1.2.4", tc.lib)))
			if err := verifyPnpmEdges(before, after, "dep", target, moved); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestReboundToAPeerlessSnapshotIsChecked(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	packages := func(dep string, extra string) string {
		return "  dep@" + dep + ":\n    resolution: {integrity: d}\n  lib@7.0.0:\n    resolution: {integrity: l}\n  leaf@1.0.0:\n    resolution: {integrity: f}\n  peer@1.0.0:\n    resolution: {integrity: p}\n  x@1.0.0:\n    resolution: {integrity: x}\n" + extra
	}
	// Before the fix lib only has a snapshot with its peer. The parser
	// still knows lib@7.0.0 as a package.
	before := mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.3", ""),
		"  dep@1.2.3: {}\n  leaf@1.0.0: {}\n  peer@1.0.0: {}\n  lib@7.0.0(peer@1.0.0):\n    dependencies:\n      leaf: 1.0.0\n      peer: 1.0.0\n  x@1.0.0:\n    dependencies:\n      lib: 7.0.0(peer@1.0.0)\n"))
	cases := []struct {
		name, leaf, extra string
		ok                bool
	}{
		{"the peerless snapshot uses installed versions", "1.0.0", "", true},
		{"the peerless snapshot brings in a new version", "2.0.0", "  leaf@2.0.0:\n    resolution: {integrity: g}\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			after := mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.4", tc.extra),
				"  dep@1.2.4: {}\n  leaf@1.0.0: {}\n  leaf@2.0.0: {}\n  peer@1.0.0: {}\n  lib@7.0.0:\n    dependencies:\n      leaf: "+tc.leaf+"\n  x@1.0.0:\n    dependencies:\n      lib: 7.0.0\n"))
			if err := verifyPnpmEdges(before, after, "dep", target, moved); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestNewSnapshotMustNotUseTheBumpedPackage(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	packages := func(versions ...string) string {
		out := "  lib@7.0.0:\n    resolution: {integrity: l}\n  peer@1.0.0:\n    resolution: {integrity: p}\n  peer@2.0.0:\n    resolution: {integrity: q}\n  x@1.0.0:\n    resolution: {integrity: x}\n"
		for _, v := range versions {
			out += "  dep@" + v + ":\n    resolution: {integrity: d}\n"
		}
		return out
	}
	// x uses lib, which uses the moved copy. The target and another
	// release line are installed already.
	before := mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.3", "1.2.4", "2.0.0"),
		"  dep@1.2.3: {}\n  dep@1.2.4: {}\n  dep@2.0.0: {}\n  peer@1.0.0: {}\n  peer@2.0.0: {}\n  lib@7.0.0(peer@1.0.0):\n    dependencies:\n      dep: 1.2.3\n      peer: 1.0.0\n  x@1.0.0:\n    dependencies:\n      lib: 7.0.0(peer@1.0.0)\n"))
	after := func(libKey, dep string) pnpmLock {
		peer := strings.TrimSuffix(strings.TrimPrefix(libKey, "7.0.0(peer@"), ")")
		return mustPnpmLock(t, pnpmLock9("    {}\n", packages("1.2.4", "2.0.0"),
			"  dep@1.2.4: {}\n  dep@2.0.0: {}\n  peer@1.0.0: {}\n  peer@2.0.0: {}\n  lib@"+libKey+":\n    dependencies:\n      dep: "+dep+"\n      peer: "+peer+"\n  x@1.0.0:\n    dependencies:\n      lib: "+libKey+"\n"))
	}
	cases := []struct {
		name, libKey, dep string
		ok                bool
	}{
		{"the old snapshot gets the target", "7.0.0(peer@1.0.0)", "1.2.4", true},
		{"the old snapshot gets another installed version", "7.0.0(peer@1.0.0)", "2.0.0", false},
		{"a new snapshot uses another installed version", "7.0.0(peer@2.0.0)", "2.0.0", false},
		{"a new snapshot uses the installed target", "7.0.0(peer@2.0.0)", "1.2.4", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyPnpmEdges(before, after(tc.libKey, tc.dep), "dep", target, moved); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestReboundToASnapshotThatReachesTheBumpedPackage(t *testing.T) {
	target, moved := mustVersion(t, "1.2.4"), []version{mustVersion(t, "1.2.3")}
	packages := func(extra string, versions ...string) string {
		out := "  lib@7.1.0:\n    resolution: {integrity: m}\n  mid@1.0.0:\n    resolution: {integrity: n}\n  x@1.0.0:\n    resolution: {integrity: x}\n" + extra
		for _, v := range versions {
			out += "  dep@" + v + ":\n    resolution: {integrity: d}\n"
		}
		return out
	}
	const oldLib = "  lib@7.0.0:\n    resolution: {integrity: l}\n"
	// libDeps is what lib@7.1.0, installed before and after, depends on.
	lock := func(t *testing.T, extra string, versions []string, lib, libDeps, pinned string) pnpmLock {
		snapshots := "  mid@1.0.0:\n    dependencies:\n      dep: 2.0.0\n  lib@7.1.0:" + libDeps + "  p@1.0.0:\n    dependencies:\n      dep: " + pinned + "\n  x@1.0.0:\n    dependencies:\n      lib: " + lib + "\n"
		for _, v := range versions {
			snapshots += "  dep@" + v + ": {}\n"
		}
		if lib == "7.0.0" {
			snapshots += "  lib@7.0.0:\n    dependencies:\n      dep: 1.2.3\n"
		}
		return mustPnpmLock(t, pnpmLock9("    {}\n", packages(extra, versions...), snapshots))
	}
	cases := []struct {
		name, libDeps string
		ok            bool
	}{
		{"the installed copy does not use the bumped package", " {}\n", true},
		{"the installed copy uses another version", "\n    dependencies:\n      dep: 2.0.0\n", false},
		{"the installed copy reaches another version through a package", "\n    dependencies:\n      mid: 1.0.0\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := lock(t, oldLib, []string{"1.2.3", "2.0.0"}, "7.0.0", tc.libDeps, "1.2.3")
			after := lock(t, "", []string{"1.2.4", "2.0.0"}, "7.1.0", tc.libDeps, "1.2.4")
			if err := verifyPnpmEdges(before, after, "dep", target, moved); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
	// The installed copy gains a dependency when x is re-bound to it.
	const leaf = "  leaf@1.0.0:\n    resolution: {integrity: f}\n"
	gains := []struct {
		name, extra, dep string
		ok               bool
	}{
		{"on an installed version", "", "leaf: 1.0.0", true},
		{"on a version the fix adds", "  leaf@2.0.0:\n    resolution: {integrity: g}\n", "leaf: 2.0.0", false},
	}
	for _, tc := range gains {
		t.Run("the installed copy gains a dependency "+tc.name, func(t *testing.T) {
			before := lock(t, oldLib+leaf, []string{"1.2.3", "2.0.0"}, "7.0.0", " {}\n", "1.2.3")
			after := lock(t, leaf+tc.extra, []string{"1.2.4", "2.0.0"}, "7.1.0", "\n    dependencies:\n      "+tc.dep+"\n", "1.2.4")
			if err := verifyPnpmEdges(before, after, "dep", target, moved); (err == nil) != tc.ok {
				t.Fatalf("got %v", err)
			}
		})
	}
}
