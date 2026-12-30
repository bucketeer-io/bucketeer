package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// berryRCName is the configuration file a fix gives yarn in place of the
// project's own. Git does not track it, so it is never committed.
const berryRCName = ".yarnrc.security-fix.yml"

var berryInstalls = map[string]string{}

// installBerry installs the yarn release the repository pins into a directory
// of its own, as installPnpm does for pnpm. The copy a repository keeps under
// .yarn/releases is not run. A digest in packageManager is the one Corepack
// checks, of the yarn.js file, and it is checked before that file runs.
func installBerry(env []string, want version, digest pnpmDigest) (string, error) {
	key := want.String() + "+" + digest.algorithm + "." + digest.hex
	if script, ok := berryInstalls[key]; ok {
		return script, nil
	}
	dir, err := os.MkdirTemp("", "security-fix-yarn-")
	if err != nil {
		return "", err
	}
	if err := run(dir, env, "npm", "install", "--prefix", dir, "--ignore-scripts", "--no-audit", "--no-fund", "--registry", pnpmRegistry, "@yarnpkg/cli-dist@"+want.String()); err != nil {
		return "", err
	}
	script := filepath.Join(dir, "node_modules", "@yarnpkg", "cli-dist", "bin", "yarn.js")
	data, err := os.ReadFile(script)
	if err != nil {
		return "", err
	}
	if err := digest.check(data); err != nil {
		return "", fmt.Errorf("yarn %s does not match the %s digest in packageManager", want, digest.algorithm)
	}
	cmd := exec.Command("node", script, "--version")
	cmd.Dir = dir
	cmd.Env = append(env, "YARN_IGNORE_PATH=1")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("yarn --version: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != want.String() {
		return "", fmt.Errorf("yarn %s was installed, but package.json asks for %s", got, want)
	}
	berryInstalls[key] = script
	return script, nil
}

// berryEnv is the environment of yarn: no YARN_ setting of the runner, and
// the configuration file of the fix.
func berryEnv(base []string) []string {
	var env []string
	for _, item := range base {
		if !strings.HasPrefix(strings.ToUpper(item), "YARN_") {
			env = append(env, item)
		}
	}
	// CI makes every install an immutable one by default. Only the last one,
	// which asks for it, is.
	return append(env, "YARN_RC_FILENAME="+berryRCName, "YARN_IGNORE_PATH=1", "YARN_ENABLE_IMMUTABLE_INSTALLS=false")
}

func applyBerry(root, directory string, item bump) error {
	cwd, err := insideRepo(root, modulePathJoin(root, directory))
	if err != nil {
		return err
	}
	start, err := changedFiles(root)
	if err != nil {
		return err
	}
	project, err := readBerryProject(root, cwd)
	if err != nil {
		return err
	}
	plan, err := planBerryUpdate(project.lock, project.manifests, item.name, item.target, item.action)
	if err != nil {
		return err
	}
	edits, err := berryEdits(root, cwd, item.name, plan)
	if err != nil {
		return err
	}
	lockPath := filepath.Join(cwd, "yarn.lock")
	planned := []string{lockPath}
	for path := range edits {
		planned = append(planned, path)
	}
	allowed, err := plannedFiles(root, planned)
	if err != nil {
		return err
	}
	base := dependencyEnv()
	script, err := installBerry(base, project.yarn, project.digest)
	if err != nil {
		return err
	}
	rcPath := filepath.Join(cwd, berryRCName)
	rc, err := os.OpenFile(rcPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer os.Remove(rcPath)
	if _, err := rc.WriteString(project.config); err != nil {
		rc.Close()
		return err
	}
	if err := rc.Close(); err != nil {
		return err
	}
	env := berryEnv(base)
	yarn := func(args ...string) error {
		return run(cwd, env, "node", append([]string{script}, args...)...)
	}
	if len(edits) > 0 {
		for path, text := range edits {
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				return err
			}
		}
		if err := yarn("install", "--mode=update-lockfile"); err != nil {
			return err
		}
	}
	for _, descriptor := range plan.locked {
		if err := yarn("set", "resolution", descriptor, "npm:"+item.target.String()); err != nil {
			return err
		}
	}
	if err := yarn("install", "--immutable", "--mode=skip-build"); err != nil {
		return err
	}
	text, err := os.ReadFile(lockPath)
	if err != nil {
		return err
	}
	after, err := parseBerryLock(string(text))
	if err != nil {
		return err
	}
	if err := verifyBerryLock(project.lock, after, item.name, item.target, plan.moved); err != nil {
		return err
	}
	return onlyChanged(root, start, allowed)
}

// berryEdits renders the package.json files the plan changes, by path.
func berryEdits(root, cwd, name string, plan berryPlan) (map[string]string, error) {
	edits := map[string]string{}
	read := func(workspace string) (string, string, error) {
		dir, err := importerDir(root, cwd, workspace)
		if err != nil {
			return "", "", err
		}
		path := filepath.Join(dir, "package.json")
		if text, ok := edits[path]; ok {
			return path, text, nil
		}
		data, err := os.ReadFile(path)
		return path, string(data), err
	}
	for _, spec := range plan.sortedSpecs() {
		path, text, err := read(spec.workspace)
		if err != nil {
			return nil, err
		}
		if edits[path], err = setDependencySpec(text, spec.section, name, plan.specs[spec]); err != nil {
			return nil, err
		}
	}
	if len(plan.resolutions) > 0 {
		path, text, err := read(".")
		if err != nil {
			return nil, err
		}
		merged, _, _, _, err := findResolutions(text)
		if err != nil {
			return nil, err
		}
		if merged == nil {
			merged = map[string]string{}
		}
		for key, value := range plan.resolutions {
			merged[key] = value
		}
		if edits[path], err = upsertResolutions(text, merged); err != nil {
			return nil, err
		}
	}
	return edits, nil
}
