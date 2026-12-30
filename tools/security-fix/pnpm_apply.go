package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
)

// pnpmFlags go on every pnpm command. Hooks in a pnpmfile and lifecycle
// scripts are project code, and a project that needs its pnpmfile is left to
// a person. The pnpm version is the one installed for the repository's
// packageManager, so pnpm must not switch to another on its own.
var pnpmFlags = []string{"--ignore-scripts", "--ignore-pnpmfile", "--config.manage-package-manager-versions=false"}

// pnpmTool runs one pnpm release, installed by installPnpm.
type pnpmTool struct {
	script string
}

func (p pnpmTool) run(dir string, env []string, args ...string) error {
	full := append([]string{p.script}, args...)
	return run(dir, env, "node", append(full, pnpmFlags...)...)
}

var pnpmInstalls = map[string]pnpmTool{}

const pnpmRegistry = "https://registry.npmjs.org/"

// installPnpm installs the pnpm release the repository pins into a directory
// of its own, the first time a fix needs it. It does not depend on Corepack,
// which newer Node.js releases leave out, and a repository without a pnpm fix
// never downloads it. The tarball is fetched first, so a digest pinned in
// packageManager is checked, as Corepack would, before anything of it runs.
func installPnpm(env []string, want version, digest pnpmDigest) (pnpmTool, error) {
	key := want.String() + "+" + digest.algorithm + "." + digest.hex
	if tool, ok := pnpmInstalls[key]; ok {
		return tool, nil
	}
	dir, err := os.MkdirTemp("", "security-fix-pnpm-")
	if err != nil {
		return pnpmTool{}, err
	}
	// Always the public registry, whatever npm configuration is in effect:
	// the release is the one pnpm published, not one a mirror serves.
	if err := run(dir, env, "npm", "pack", "--ignore-scripts", "--registry", pnpmRegistry, "--pack-destination", dir, "pnpm@"+want.String()); err != nil {
		return pnpmTool{}, err
	}
	tarball := filepath.Join(dir, "pnpm-"+want.String()+".tgz")
	data, err := os.ReadFile(tarball)
	if err != nil {
		return pnpmTool{}, err
	}
	if err := digest.check(data); err != nil {
		return pnpmTool{}, err
	}
	if err := run(dir, env, "npm", "install", "--prefix", dir, "--ignore-scripts", "--no-audit", "--no-fund", "--registry", pnpmRegistry, tarball); err != nil {
		return pnpmTool{}, err
	}
	tool := pnpmTool{script: filepath.Join(dir, "node_modules", "pnpm", "bin", "pnpm.cjs")}
	cmd := exec.Command("node", tool.script, "--version")
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return pnpmTool{}, fmt.Errorf("pnpm --version: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != want.String() {
		return pnpmTool{}, fmt.Errorf("pnpm %s was installed, but package.json asks for %s", got, want)
	}
	pnpmInstalls[key] = tool
	return tool, nil
}

// insideRepo resolves path, following symlinks, and refuses it unless it is
// in the repository. A workspace project or a manifest that links outside
// the checkout is never run in or written.
func insideRepo(root, path string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || !filepath.IsLocal(rel) && rel != "." {
		return "", fmt.Errorf("%s is outside the repository", relPath(root, path))
	}
	return real, nil
}

// importerDir is the directory of a workspace project, refusing an id or a
// symlink that leaves the repository.
func importerDir(root, cwd, importer string) (string, error) {
	dir := cwd
	if importer != "." {
		if !filepath.IsLocal(filepath.FromSlash(importer)) {
			return "", fmt.Errorf("unexpected workspace project %q", importer)
		}
		dir = filepath.Join(cwd, filepath.FromSlash(importer))
	}
	real, err := insideRepo(root, dir)
	if err != nil {
		return "", err
	}
	if _, err := insideRepo(root, filepath.Join(dir, "package.json")); err != nil {
		return "", err
	}
	return real, nil
}

func applyPnpm(root string, item bump) error {
	// pnpm runs dependency lifecycle scripts. They get the same environment
	// as yarn's, without the tokens, and --ignore-scripts keeps them from
	// running at all.
	env := dependencyEnv()
	for _, directory := range item.directories {
		cwd, err := insideRepo(root, modulePathJoin(root, directory))
		if err != nil {
			return err
		}
		lockPath := filepath.Join(cwd, pnpmLockName)
		manifestPath := filepath.Join(cwd, "package.json")
		for _, path := range []string{lockPath, manifestPath} {
			if _, err := insideRepo(root, path); err != nil {
				return err
			}
			if err := regularFile(root, path); err != nil {
				return err
			}
		}
		// A bump can cover several projects. Each is checked against the
		// worktree as it was before its own pnpm run, so the changes of a
		// project already verified are kept, and cannot be altered later.
		start, err := changedFiles(root)
		if err != nil {
			return err
		}
		lockText, err := os.ReadFile(lockPath)
		if err != nil {
			return err
		}
		manifestText, err := os.ReadFile(manifestPath)
		if err != nil {
			return err
		}
		var manifest map[string]any
		if err := json.Unmarshal(manifestText, &manifest); err != nil {
			return err
		}
		pnpmVersion, err := pnpmManagerVersion(manifest)
		if err != nil {
			return err
		}
		digest, err := pnpmManagerDigest(manifest)
		if err != nil {
			return err
		}
		before, err := parsePnpmLock(string(lockText))
		if err != nil {
			return err
		}
		if usesPnpmfile(cwd, before) {
			return fmt.Errorf("%s uses a pnpmfile, which the bot does not run", directory)
		}
		plan, err := planPnpmUpdate(before, item.name, item.target, item.action)
		if err != nil {
			return err
		}
		if err := checkPnpmDirect(root, cwd, plan); err != nil {
			return err
		}
		pnpm, err := installPnpm(env, pnpmVersion, digest)
		if err != nil {
			return err
		}
		// Written before pnpm update: an existing pin of a direct
		// dependency to a moving version would otherwise hold it back.
		overrides, err := writePnpmOverrides(root, cwd, pnpmVersion, item.name, item.target, plan)
		if err != nil {
			return err
		}
		pins := overrides.merged
		// The files the fix may change. Anything else pnpm writes, such as
		// the lockfile of another project when the workspace does not share
		// one, is refused rather than committed unchecked.
		// They are resolved now, before pnpm runs, so pnpm cannot point a
		// planned path somewhere else.
		planned := []string{lockPath}
		if overrides.changed {
			planned = append(planned, overrides.path)
		}
		for _, direct := range plan.direct {
			dir, err := importerDir(root, cwd, direct.importer)
			if err != nil {
				return err
			}
			planned = append(planned, filepath.Join(dir, "package.json"))
		}
		allowed, err := plannedFiles(root, planned)
		if err != nil {
			return err
		}
		for _, direct := range plan.direct {
			if err := pnpmUpdateDirect(root, cwd, pnpm, env, direct, item.name, item.target); err != nil {
				return err
			}
		}
		// CI makes a frozen install the default, so the first install asks
		// for the lockfile to be written. The second proves it is consistent.
		if err := pnpm.run(cwd, env, "install", "--no-frozen-lockfile"); err != nil {
			return err
		}
		if err := pnpm.run(cwd, env, "install", "--frozen-lockfile"); err != nil {
			return err
		}
		updated, err := os.ReadFile(lockPath)
		if err != nil {
			return err
		}
		after, err := parsePnpmLock(string(updated))
		if err != nil {
			return err
		}
		if err := verifyPnpmOverrides(after, pins); err != nil {
			return err
		}
		if err := verifyPnpmEdges(before, after, item.name, item.target, plan.moved); err != nil {
			return err
		}
		if err := onlyChanged(root, start, allowed); err != nil {
			return err
		}
	}
	return nil
}

// regularFile refuses a path that is not a regular file itself, such as a
// symlink. It is checked before the bot, or pnpm, writes the file.
func regularFile(root, path string) error {
	kind, _, err := fileState(path)
	if err != nil {
		return err
	}
	if kind != "file" && kind != "executable" {
		return fmt.Errorf("%s is not a regular file", relPath(root, path))
	}
	return nil
}

// repoFile refuses a file the bot must not read or write: one that is not a
// regular file itself, or that is reached through a link out of the
// repository. Planning and the fix share it, so a file the fix would refuse
// is reported in the dry run.
func repoFile(root, path string) error {
	if err := regularFile(root, path); err != nil {
		return err
	}
	_, err := insideRepo(root, path)
	return err
}

// checkPnpmDirect checks the manifests pnpm update would rewrite.
func checkPnpmDirect(root, cwd string, plan pnpmPlan) error {
	for _, direct := range plan.direct {
		if _, err := importerDir(root, cwd, direct.importer); err != nil {
			return err
		}
		// Named by its path in the checkout, which the message shows.
		manifest := filepath.Join(cwd, filepath.FromSlash(direct.importer), "package.json")
		if err := regularFile(root, manifest); err != nil {
			return err
		}
	}
	return nil
}

// gitTop is the resolved top directory of the repository's worktree.
func gitTop(root string) (string, error) {
	top, err := gitText(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(top))
}

// fileState describes what Git would commit for a path: whether it is a
// regular file, a symlink or gone, its executable bit, and its contents or
// link target. The path itself is never followed.
func fileState(path string) (kind, contents string, err error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "deleted", "", nil
	}
	if err != nil {
		return "", "", err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		return "symlink", target, err
	case !info.Mode().IsRegular():
		return "other", "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	kind = "file"
	if info.Mode()&0o111 != 0 {
		kind = "executable"
	}
	return kind, string(data), nil
}

// changedFiles lists the tracked files that differ from HEAD, by their path
// in the repository, with their state. The bot commits every tracked change,
// and the worktree is reset before each fix.
func changedFiles(root string) (map[string][2]string, error) {
	top, err := gitTop(root)
	if err != nil {
		return nil, err
	}
	changed, err := gitText(root, "diff", "--name-only", "-z", "HEAD")
	if err != nil {
		return nil, err
	}
	out := map[string][2]string{}
	for _, name := range strings.Split(changed, "\x00") {
		if name == "" {
			continue
		}
		kind, contents, err := fileState(filepath.Join(top, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		out[name] = [2]string{kind, contents}
	}
	return out, nil
}

// plannedFiles are the files a fix may change, by their path in the
// repository, with the kind each has now. A planned path must be a regular
// file reached through no symlink, so it names the file Git tracks.
func plannedFiles(root string, paths []string) (map[string]string, error) {
	top, err := gitTop(root)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, path := range paths {
		dir, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return nil, err
		}
		full := filepath.Join(dir, filepath.Base(path))
		rel, err := filepath.Rel(top, full)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fmt.Errorf("%s is outside the repository", relPath(root, path))
		}
		kind, _, err := fileState(full)
		if err != nil {
			return nil, err
		}
		if kind != "file" && kind != "executable" {
			return nil, fmt.Errorf("%s is not a regular file", filepath.ToSlash(rel))
		}
		out[filepath.ToSlash(rel)] = kind
	}
	return out, nil
}

// onlyChanged refuses any tracked change since start but to the contents of
// an allowed file. An allowed file keeps its kind: it does not become a
// symlink or change its executable bit.
func onlyChanged(root string, start map[string][2]string, allowed map[string]string) error {
	now, err := changedFiles(root)
	if err != nil {
		return err
	}
	for name, state := range now {
		if kind, ok := allowed[name]; ok {
			if state[0] != kind {
				return fmt.Errorf("the install changed the type or mode of %s", name)
			}
			continue
		}
		if before, was := start[name]; was && before == state {
			continue
		}
		return fmt.Errorf("the install changed %s, which the fix does not plan to change", name)
	}
	// A file changed before, and now back as it was in HEAD.
	for name := range start {
		if _, still := now[name]; !still {
			if _, ok := allowed[name]; !ok {
				return fmt.Errorf("the install changed %s, which the fix does not plan to change", name)
			}
		}
	}
	return nil
}

// pnpmUpdateDirect moves a direct dependency with pnpm update, which keeps
// the range style of its spec. Only that spec is written back, since pnpm
// update also reformats package.json.
func pnpmUpdateDirect(root, cwd string, pnpm pnpmTool, env []string, direct pnpmDirect, name string, target version) error {
	dir, err := importerDir(root, cwd, direct.importer)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(dir, "package.json")
	if err := regularFile(root, manifestPath); err != nil {
		return err
	}
	original, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	if err := pnpm.run(dir, env, "update", name+"@"+target.String()); err != nil {
		return err
	}
	updated, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var manifest map[string]any
	if err := json.Unmarshal(updated, &manifest); err != nil {
		return err
	}
	deps, _ := manifest[direct.section].(map[string]any)
	spec, _ := deps[name].(string)
	if spec == "" {
		return fmt.Errorf("pnpm update left no %s spec for %s", direct.section, name)
	}
	restored, err := setDependencySpec(string(original), direct.section, name, spec)
	if err != nil {
		return err
	}
	return os.WriteFile(manifestPath, []byte(restored), 0o644)
}

// pnpmOverrideEdit is the overrides file a fix writes and its new text.
// changed is false when the merged overrides are already there.
type pnpmOverrideEdit struct {
	path, text string
	merged     map[string]string
	changed    bool
}

// preparePnpmOverrides merges the pins of the plan into the overrides pnpm
// reads, and renders the file, without writing it. Planning runs it too, so a
// conflicting override or a file the bot cannot rewrite is reported in the
// dry run instead of failing when the fix is applied.
func preparePnpmOverrides(root, cwd string, pnpmVersion version, name string, target version, plan pnpmPlan) (pnpmOverrideEdit, error) {
	manifestPath := filepath.Join(cwd, "package.json")
	workspacePath := filepath.Join(cwd, "pnpm-workspace.yaml")
	if err := repoFile(root, manifestPath); err != nil {
		return pnpmOverrideEdit{}, err
	}
	// A workspace file that is there, even as a broken link, is checked
	// before it is read.
	if _, err := os.Lstat(workspacePath); err == nil {
		if err := repoFile(root, workspacePath); err != nil {
			return pnpmOverrideEdit{}, err
		}
	}
	manifestText, err := os.ReadFile(manifestPath)
	if err != nil {
		return pnpmOverrideEdit{}, err
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestText, &manifest); err != nil {
		return pnpmOverrideEdit{}, err
	}
	workspaceText, workspaceErr := os.ReadFile(workspacePath)
	inWorkspace := overridesInWorkspace(manifest, workspaceErr == nil, pnpmVersion)
	var existing map[string]string
	if inWorkspace {
		if existing, err = workspaceOverrides(string(workspaceText)); err != nil {
			return pnpmOverrideEdit{}, err
		}
	} else {
		existing = manifestOverrides(manifest)
	}
	merged, err := mergePnpmOverrides(existing, plan.overrides, name, target, plan.moved)
	if err != nil {
		return pnpmOverrideEdit{}, err
	}
	edit := pnpmOverrideEdit{path: manifestPath, merged: merged}
	if len(merged) == len(existing) && (len(merged) == 0 || reflect.DeepEqual(merged, existing)) {
		return edit, nil
	}
	text, upsert := string(manifestText), upsertManifestOverrides
	if inWorkspace {
		edit.path, text, upsert = workspacePath, string(workspaceText), upsertWorkspaceOverrides
	}
	if edit.text, err = upsert(text, merged); err != nil {
		return pnpmOverrideEdit{}, err
	}
	edit.changed = true
	return edit, nil
}

// writePnpmOverrides writes the merged overrides, and returns what it wrote.
func writePnpmOverrides(root, cwd string, pnpmVersion version, name string, target version, plan pnpmPlan) (pnpmOverrideEdit, error) {
	edit, err := preparePnpmOverrides(root, cwd, pnpmVersion, name, target, plan)
	if err != nil || !edit.changed {
		return edit, err
	}
	if _, err := insideRepo(root, edit.path); err != nil {
		return pnpmOverrideEdit{}, err
	}
	// The destination itself must be a regular file: writing through a
	// symlink would change its target, even one inside the checkout.
	if err := regularFile(root, edit.path); err != nil {
		return pnpmOverrideEdit{}, err
	}
	return edit, os.WriteFile(edit.path, []byte(edit.text), 0o644)
}
