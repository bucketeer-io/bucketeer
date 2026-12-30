package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// writeBerryConfigs writes the configuration files a fix gives yarn in place
// of the repository's own, and returns their name. Yarn also reads a file of
// that name in any directory above, so the name is a new one each time, which
// the repository cannot have a file for. Git does not track the files, so they
// are never committed. remove deletes them, also after an error.
func writeBerryConfigs(cwd string, configs map[string]string) (name string, remove func(), err error) {
	var written []string
	remove = func() {
		for _, path := range written {
			os.Remove(path)
		}
	}
	first, err := os.CreateTemp(cwd, ".yarnrc.security-fix-*.yml")
	if err != nil {
		return "", remove, err
	}
	written = append(written, first.Name())
	if err := first.Close(); err != nil {
		return "", remove, err
	}
	name = filepath.Base(first.Name())
	for dir, text := range configs {
		path := filepath.Join(dir, name)
		if dir != cwd {
			file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return "", remove, err
			}
			written = append(written, path)
			if err := file.Close(); err != nil {
				return "", remove, err
			}
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return "", remove, err
		}
	}
	return name, remove, nil
}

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
// the configuration files of the fix.
func berryEnv(base []string, rcName string) []string {
	var env []string
	for _, item := range base {
		if !strings.HasPrefix(strings.ToUpper(item), "YARN_") {
			env = append(env, item)
		}
	}
	// CI makes every install an immutable one by default. Only the last one,
	// which asks for it, is.
	return append(env, "YARN_RC_FILENAME="+rcName, "YARN_IGNORE_PATH=1", "YARN_ENABLE_IMMUTABLE_INSTALLS=false")
}

// berrySandbox is how Node.js runs yarn: with its permission model, which
// stops yarn from starting any process. Lifecycle scripts, a git dependency
// and an "exec:" one, which can also come with a new release, all need one.
// Yarn unpacks archives in worker threads.
var berrySandbox = []string{"--permission", "--allow-fs-read=*", "--allow-fs-write=*", "--allow-worker"}

// berryAlias is a dependency the project has only while the target is resolved.
const berryAlias = "bucketeer-security-fix-target"

// lockHeader matches the line that starts a lockfile entry. A long one is
// written as "? key", with the colon on the next line.
var lockHeader = regexp.MustCompile(`^(\? )?"([^"]+)"(:?)$`)

// lockTarget moves descriptors to the entry berryAlias resolved, which is the
// target release as yarn wrote it. An entry left with none is dropped.
func lockTarget(text, name string, target version, descriptors []string) (string, error) {
	alias := berryAlias + "@npm:" + name + "@" + target.String()
	moving := stringSetFrom(descriptors)
	var out []string
	found, skipping := false, false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, " ") || line == ":" {
			if !skipping {
				out = append(out, line)
			}
			continue
		}
		skipping = false
		match := lockHeader.FindStringSubmatch(line)
		if match == nil {
			out = append(out, line)
			continue
		}
		kept := map[string]bool{}
		isTarget := false
		for _, descriptor := range strings.Split(match[2], ", ") {
			isTarget = isTarget || descriptor == alias
			if !moving[descriptor] {
				kept[descriptor] = true
			}
		}
		if isTarget {
			found = true
			for descriptor := range moving {
				kept[descriptor] = true
			}
		}
		if len(kept) == 0 {
			skipping = true
			continue
		}
		out = append(out, match[1]+`"`+strings.Join(sortedKeys(kept), ", ")+`"`+match[3])
	}
	if !found {
		return "", fmt.Errorf("yarn did not resolve %s %s", name, target)
	}
	return strings.Join(out, "\n"), nil
}

// withBerryAlias adds the alias to the dependencies of a package.json.
func withBerryAlias(text, name string, target version) (string, error) {
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &manifest); err != nil {
		return "", err
	}
	deps := map[string]string{}
	if section, ok := manifest["dependencies"]; ok {
		if err := json.Unmarshal(section, &deps); err != nil {
			return "", err
		}
	}
	deps[berryAlias] = "npm:" + name + "@" + target.String()
	section, err := json.Marshal(deps)
	if err != nil {
		return "", err
	}
	manifest["dependencies"] = section
	out, err := json.Marshal(manifest)
	return string(out), err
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
	rcName, removeConfigs, err := writeBerryConfigs(cwd, project.configs)
	defer removeConfigs()
	if err != nil {
		return err
	}
	env := berryEnv(base, rcName)
	yarn := func(args ...string) error {
		return run(cwd, env, "node", append(append(append([]string{}, berrySandbox...), script), args...)...)
	}
	for path, text := range edits {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	// Yarn resolves the target release under an alias, next to the copy it
	// replaces, and the descriptors are then moved to that entry. "yarn set
	// resolution" would do the same, but it always installs and builds, and
	// "yarn up" takes the newest release instead of the target. In this mode
	// yarn only writes the lockfile.
	if len(plan.locked) > 0 {
		manifestPath := filepath.Join(cwd, "package.json")
		manifest, err := os.ReadFile(manifestPath)
		if err != nil {
			return err
		}
		withAlias, err := withBerryAlias(string(manifest), item.name, item.target)
		if err != nil {
			return err
		}
		if err := os.WriteFile(manifestPath, []byte(withAlias), 0o644); err != nil {
			return err
		}
		if err := yarn("install", "--mode=update-lockfile"); err != nil {
			return err
		}
		if err := os.WriteFile(manifestPath, manifest, 0o644); err != nil {
			return err
		}
		resolved, err := os.ReadFile(lockPath)
		if err != nil {
			return err
		}
		locked, err := lockTarget(string(resolved), item.name, item.target, plan.locked)
		if err != nil {
			return err
		}
		if err := os.WriteFile(lockPath, []byte(locked), 0o644); err != nil {
			return err
		}
	}
	if err := yarn("install", "--mode=update-lockfile"); err != nil {
		return err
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
	if err := verifyBerryLock(project.lock, after, item.name, item.target, plan); err != nil {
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
