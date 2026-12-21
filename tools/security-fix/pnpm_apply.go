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
		allowed := []string{lockPath}
		if overrides.changed {
			allowed = append(allowed, overrides.path)
		}
		for _, direct := range plan.direct {
			if err := pnpmUpdateDirect(root, cwd, pnpm, env, direct, item.name, item.target); err != nil {
				return err
			}
			dir, err := importerDir(root, cwd, direct.importer)
			if err != nil {
				return err
			}
			allowed = append(allowed, filepath.Join(dir, "package.json"))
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

// changedFiles lists the tracked files that differ from HEAD, by their
// resolved path, with their contents. The bot commits every tracked change,
// and the worktree is reset before each fix.
func changedFiles(root string) (map[string]string, error) {
	top, err := gitText(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	changed, err := gitText(root, "diff", "--name-only", "-z", "HEAD")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, name := range strings.Split(changed, "\x00") {
		if name == "" {
			continue
		}
		path := filepath.Join(strings.TrimSpace(top), filepath.FromSlash(name))
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			// Deleted: there is nothing to resolve or read.
			out[path] = "\x00deleted"
			continue
		}
		data, err := os.ReadFile(real)
		if err != nil {
			return nil, err
		}
		out[real] = string(data)
	}
	return out, nil
}

// onlyChanged refuses any tracked change since start to a file but allowed.
func onlyChanged(root string, start map[string]string, allowed []string) error {
	ok := map[string]bool{}
	for _, path := range allowed {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		ok[real] = true
	}
	now, err := changedFiles(root)
	if err != nil {
		return err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	root = realRoot
	for path, contents := range now {
		if ok[path] {
			continue
		}
		if before, was := start[path]; was && before == contents {
			continue
		}
		return fmt.Errorf("pnpm changed %s, which the fix does not plan to change", relPath(root, path))
	}
	// A file changed before, and now back as it was in HEAD.
	for path := range start {
		if _, still := now[path]; !still && !ok[path] {
			return fmt.Errorf("pnpm changed %s, which the fix does not plan to change", relPath(root, path))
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
func preparePnpmOverrides(cwd string, pnpmVersion version, name string, target version, plan pnpmPlan) (pnpmOverrideEdit, error) {
	manifestPath := filepath.Join(cwd, "package.json")
	workspacePath := filepath.Join(cwd, "pnpm-workspace.yaml")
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
	edit, err := preparePnpmOverrides(cwd, pnpmVersion, name, target, plan)
	if err != nil || !edit.changed {
		return edit, err
	}
	if _, err := insideRepo(root, edit.path); err != nil {
		return pnpmOverrideEdit{}, err
	}
	return edit, os.WriteFile(edit.path, []byte(edit.text), 0o644)
}
