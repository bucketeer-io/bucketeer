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

var pnpmInstalls = map[version]pnpmTool{}

// installPnpm installs the pnpm release the repository pins into a directory
// of its own, the first time a fix needs it. It does not depend on Corepack,
// which newer Node.js releases leave out, and a repository without a pnpm fix
// never downloads it.
func installPnpm(env []string, want version) (pnpmTool, error) {
	if tool, ok := pnpmInstalls[want]; ok {
		return tool, nil
	}
	dir, err := os.MkdirTemp("", "security-fix-pnpm-")
	if err != nil {
		return pnpmTool{}, err
	}
	if err := run(dir, env, "npm", "install", "--prefix", dir, "--ignore-scripts", "--no-audit", "--no-fund", "pnpm@"+want.String()); err != nil {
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
	pnpmInstalls[want] = tool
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
		pnpm, err := installPnpm(env, pnpmVersion)
		if err != nil {
			return err
		}
		// Written before pnpm update: an existing pin of a direct
		// dependency to a moving version would otherwise hold it back.
		pins, err := writePnpmOverrides(root, cwd, pnpmVersion, item.name, item.target, plan)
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

// writePnpmOverrides merges the pins into the overrides pnpm reads, writes
// the file only when that changes them, and returns every override set.
func writePnpmOverrides(root, cwd string, pnpmVersion version, name string, target version, plan pnpmPlan) (map[string]string, error) {
	manifestPath := filepath.Join(cwd, "package.json")
	workspacePath := filepath.Join(cwd, "pnpm-workspace.yaml")
	manifestText, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestText, &manifest); err != nil {
		return nil, err
	}
	workspaceText, workspaceErr := os.ReadFile(workspacePath)
	inWorkspace := overridesInWorkspace(manifest, workspaceErr == nil, pnpmVersion)
	var existing map[string]string
	if inWorkspace {
		if existing, err = workspaceOverrides(string(workspaceText)); err != nil {
			return nil, err
		}
	} else {
		existing = manifestOverrides(manifest)
	}
	merged, err := mergePnpmOverrides(existing, plan.overrides, name, target, plan.moved)
	if err != nil {
		return nil, err
	}
	if len(merged) == len(existing) && (len(merged) == 0 || reflect.DeepEqual(merged, existing)) {
		return merged, nil
	}
	path, text, upsert := manifestPath, string(manifestText), upsertManifestOverrides
	if inWorkspace {
		path, text, upsert = workspacePath, string(workspaceText), upsertWorkspaceOverrides
	}
	if _, err := insideRepo(root, path); err != nil {
		return nil, err
	}
	updated, err := upsert(text, merged)
	if err != nil {
		return nil, err
	}
	return merged, os.WriteFile(path, []byte(updated), 0o644)
}
