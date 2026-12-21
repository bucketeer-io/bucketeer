package main

import (
	"os"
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

func TestPnpmRefAndKey(t *testing.T) {
	cases := []struct {
		name, ref, wantName, wantVersion string
		ok                               bool
	}{
		{"dep", "1.2.3", "dep", "1.2.3", true},
		{"dep", "1.2.3(peer@1.0.0)(other@2.0.0)", "dep", "1.2.3", true},
		{"alias", "dep@1.2.3", "dep", "1.2.3", true},
		{"alias", "npm:@scope/dep@1.2.3", "@scope/dep", "1.2.3", true},
		{"dep", "/dep@1.2.3(peer@1.0.0)", "dep", "1.2.3", true},
		{"root", "link:../..", "", "", false},
		{"dep", "1.2.3-beta.1", "", "", false},
	}
	for _, tc := range cases {
		gotName, gotVersion, ok := pnpmRef(tc.name, tc.ref)
		if ok != tc.ok || (ok && (gotName != tc.wantName || gotVersion.String() != tc.wantVersion)) {
			t.Errorf("pnpmRef(%s, %s) = %s %s %v", tc.name, tc.ref, gotName, gotVersion, ok)
		}
	}
	for key, want := range map[string]string{
		"@scope/a@1.2.3(b@2.0.0)": "@scope/a 1.2.3",
		"/a@1.2.3":                "a 1.2.3",
		"a@1.2.3":                 "a 1.2.3",
	} {
		name, parsed, ok := pnpmKey(key)
		if !ok || name+" "+parsed.String() != want {
			t.Errorf("pnpmKey(%s) = %s %s %v", key, name, parsed, ok)
		}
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
	if err == nil || !strings.Contains(err.Error(), "q@1.0.0>dep would also change another release line") {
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
		{"flow style at the end", "packages: ['./']\noverrides: {vite: ^7.3.8}\n", "packages: ['./']\n" + block},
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
	for importer, ok := range map[string]bool{".": true, "examples/web": true, "../other": false, "/etc": false} {
		_, err := importerDir("/repo", importer)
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
		{"an unmoved parent changed", strings.Replace(fixed, "      dep: 2.0.0", "      dep: 1.2.4", 1), "old@1.0.0 resolves dep to 1.2.4, not 2.0.0"},
		{"a parent lost the dependency", strings.Replace(fixed, "  lib@1.0.0:\n    dependencies:\n      dep: 1.2.4\n", "  lib@1.0.0: {}\n", 1), "lib@1.0.0 resolves dep to nothing, not 1.2.4"},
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
		if item.branch() != "security-fix/scope-dep-1.2.4" || item.ecosystemLabel() != "npm" {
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
	// A parent that does not have dep as a peer still has to keep it.
	lost := strings.Replace(before, "db@1.0.0(dep@1.2.3):", "db@1.0.0:", 1)
	if err := verifyPnpmEdges(mustPnpmLock(t, lost), mustPnpmLock(t, after), "dep", target, moved); err == nil || !strings.Contains(err.Error(), "db@1.0.0 resolves dep to nothing") {
		t.Fatalf("got %v", err)
	}
}
