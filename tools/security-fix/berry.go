package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// A lockfile from yarn 2 or later ("berry") is YAML, and maps each descriptor,
// such as "a@npm:^1.2.0", to one release. A fix moves the descriptors of the
// vulnerable copy to the target. One whose range accepts the target only
// changes in the lockfile, with "yarn set resolution", which takes the exact
// release rather than the newest in the range. For any other the package.json
// spec or a resolution is changed first. Yarn itself writes the lockfile, and
// the result is checked against the one from before.

const yarnRCName = ".yarnrc.yml"

// berryMinimum is the first yarn with the --mode option of yarn install.
var berryMinimum = version{3, 0, 0}

type berryEntry struct {
	Version      string            `yaml:"version"`
	Resolution   string            `yaml:"resolution"`
	Dependencies map[string]string `yaml:"dependencies"`

	descriptors []string
	// pkg and source are the two parts of the resolution, "a" and
	// "npm:1.2.3" of "a@npm:1.2.3".
	pkg, source string
	// release is set for a plain registry release, which resolved then holds.
	release  bool
	resolved version
}

type berryLockfile struct {
	metadata map[string]string
	entries  []berryEntry
}

// splitBerry splits "a@npm:^1" or "@s/a@patch:@s/a@npm%3A1.0.0#..." at the
// first "@" after the package name.
func splitBerry(text string) (string, string, bool) {
	if text == "" {
		return "", "", false
	}
	at := strings.Index(text[1:], "@")
	if at < 0 {
		return "", "", false
	}
	return text[:at+1], text[at+2:], true
}

func parseBerryLock(text string) (berryLockfile, error) {
	var nodes map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(text), &nodes); err != nil {
		return berryLockfile{}, fmt.Errorf("the yarn lockfile cannot be read")
	}
	var lock berryLockfile
	for _, key := range sortedKeys(stringSetOf(nodes)) {
		node := nodes[key]
		if key == "__metadata" {
			if err := node.Decode(&lock.metadata); err != nil {
				return berryLockfile{}, fmt.Errorf("the yarn lockfile cannot be read")
			}
			continue
		}
		var entry berryEntry
		if err := node.Decode(&entry); err != nil {
			return berryLockfile{}, fmt.Errorf("the yarn lockfile cannot be read")
		}
		var ok bool
		if entry.pkg, entry.source, ok = splitBerry(entry.Resolution); !ok {
			return berryLockfile{}, fmt.Errorf("the yarn lockfile has an entry with no resolution: %s", key)
		}
		entry.descriptors = strings.Split(key, ", ")
		if release, isNpm := strings.CutPrefix(entry.source, "npm:"); isNpm {
			entry.resolved, entry.release = parseVersion(release)
		}
		lock.entries = append(lock.entries, entry)
	}
	return lock, nil
}

func (l berryLockfile) versions(name string) []version {
	var out []version
	for _, entry := range l.entries {
		if entry.pkg == name && entry.release {
			out = append(out, entry.resolved)
		}
	}
	return out
}

// resolutions maps every descriptor to what it resolves to.
func (l berryLockfile) resolutions() map[string]string {
	out := map[string]string{}
	for _, entry := range l.entries {
		for _, descriptor := range entry.descriptors {
			out[descriptor] = entry.Resolution
		}
	}
	return out
}

// berryDescriptor is the descriptor of a dependency as the lockfile keys it.
// Yarn 3 lists a registry range without the "npm:" its key has, and yarn 4
// with it.
func berryDescriptor(name, spec string) string {
	if !strings.Contains(spec, ":") {
		spec = "npm:" + spec
	}
	return name + "@" + spec
}

// workspace is the directory of a workspace entry.
func (e berryEntry) workspace() (string, bool) {
	return strings.CutPrefix(e.source, "workspace:")
}

// berrySpec is the package.json spec of one workspace project.
type berrySpec struct {
	workspace, section string
}

type berryPlan struct {
	moved []version
	// locked are the descriptors "yarn set resolution" moves to the target.
	locked []string
	// specs and resolutions are the changes to the package.json files, for
	// ranges that do not accept the target.
	specs       map[berrySpec]string
	resolutions map[string]string
}

// berryManifests reads the package.json of every workspace project.
func berryManifests(root, cwd string, lock berryLockfile) (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	for _, entry := range lock.entries {
		workspace, ok := entry.workspace()
		if !ok {
			continue
		}
		dir, err := importerDir(root, cwd, workspace)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(dir, "package.json"))
		if err != nil {
			return nil, err
		}
		var manifest map[string]any
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("the package.json of the workspace project %s cannot be read", workspace)
		}
		out[workspace] = manifest
	}
	if out["."] == nil {
		return nil, fmt.Errorf("the yarn lockfile does not list its own project")
	}
	return out, nil
}

// berrySections are the sections of a project that list name as descriptor.
func berrySections(manifest map[string]any, name, descriptor string) []string {
	var out []string
	for _, section := range directSections {
		deps, _ := manifest[section].(map[string]any)
		if spec, ok := deps[name].(string); ok && berryDescriptor(name, spec) == descriptor {
			out = append(out, section)
		}
	}
	return out
}

// berryResolutionSelects tells whether a resolutions key is about name:
// "name", "name@<range>", or "parent/name" with either of those. "@s/name" is
// about the package @s/name.
func berryResolutionSelects(key, name string) bool {
	match := regexp.MustCompile(`^(.*/)?` + regexp.QuoteMeta(name) + `(?:@[^/]*)?$`).FindStringSubmatch(key)
	if match == nil {
		return false
	}
	parents := strings.Split(strings.TrimSuffix(match[1], "/"), "/")
	last := parents[len(parents)-1]
	return !strings.HasPrefix(last, "@")
}

// berryRange matches a range a resolutions key can name.
var berryRange = regexp.MustCompile(`^[0-9A-Za-z.^~<>=*+-]+$`)

func planBerryUpdate(lock berryLockfile, manifests map[string]map[string]any, name string, target version, action string) (berryPlan, error) {
	plan := berryPlan{
		moved: movableVersions(lock.versions(name), target, action),
		specs: map[berrySpec]string{}, resolutions: map[string]string{},
	}
	if len(plan.moved) == 0 {
		return berryPlan{}, fmt.Errorf("%s is not behind %s in the lockfile", name, target)
	}
	existing := manifestStrings(manifests["."], "resolutions")
	for _, entry := range lock.entries {
		if entry.pkg != name {
			continue
		}
		if !entry.release {
			// Such as a patch, which is made for the copy it names.
			if installed, ok := parseVersion(entry.Version); ok && versionListed(plan.moved, installed) {
				return berryPlan{}, fmt.Errorf("%s %s does not come from the registry as it is", name, installed)
			}
			continue
		}
		if !versionListed(plan.moved, entry.resolved) {
			continue
		}
		for _, descriptor := range entry.descriptors {
			dep, source, _ := splitBerry(descriptor)
			rng, isNpm := strings.CutPrefix(source, "npm:")
			if dep != name || strings.Contains(rng, "@") {
				return berryPlan{}, fmt.Errorf("%s is installed under the alias %s", name, dep)
			}
			if !isNpm {
				return berryPlan{}, fmt.Errorf("%s is selected by %s", name, descriptor)
			}
			if rangeAccepts(rng, target) {
				plan.locked = append(plan.locked, descriptor)
				continue
			}
			if err := plan.widen(lock, manifests, existing, name, descriptor, rng, target); err != nil {
				return berryPlan{}, err
			}
		}
	}
	plan.locked = sortedKeys(stringSetFrom(plan.locked))
	return plan, nil
}

// widen plans the package.json changes for a descriptor whose range does not
// accept the target, by where that range comes from.
func (p *berryPlan) widen(lock berryLockfile, manifests map[string]map[string]any, existing map[string]string, name, descriptor, rng string, target version) error {
	found, everywhere := false, false
	for key, value := range existing {
		if berryResolutionSelects(key, name) && berryDescriptor(name, value) == descriptor {
			p.resolutions[key] = target.String()
			found, everywhere = true, everywhere || key == name
		}
	}
	transitive := false
	for _, entry := range lock.entries {
		spec, ok := entry.Dependencies[name]
		if !ok || berryDescriptor(name, spec) != descriptor {
			continue
		}
		workspace, ok := entry.workspace()
		if !ok {
			transitive = true
			continue
		}
		for _, section := range berrySections(manifests[workspace], name, descriptor) {
			spec := rangePrefix(rng) + target.String()
			p.specs[berrySpec{workspace, section}] = spec
			// Yarn would take the newest release a new range accepts.
			p.locked = append(p.locked, berryDescriptor(name, spec))
			found = true
		}
	}
	if transitive && !everywhere {
		if !berryRange.MatchString(rng) {
			return fmt.Errorf("a resolution cannot select %s", descriptor)
		}
		p.resolutions[name+"@"+rng] = target.String()
		found = true
	}
	if !found {
		return fmt.Errorf("no dependency selects %s", descriptor)
	}
	return nil
}

func stringSetFrom(values []string) map[string]bool {
	set := map[string]bool{}
	for _, value := range values {
		set[value] = true
	}
	return set
}

func manifestStrings(manifest map[string]any, section string) map[string]string {
	out := map[string]string{}
	values, _ := manifest[section].(map[string]any)
	for key, value := range values {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

// berryDevOnly is the yarn 1 rule: only the devDependencies of workspace
// projects select the installed copy. A resolution hides which packages do,
// so with one the copy is taken as shipped.
func berryDevOnly(lock berryLockfile, manifests map[string]map[string]any, name string, installed version) bool {
	for key := range manifestStrings(manifests["."], "resolutions") {
		if berryResolutionSelects(key, name) {
			return false
		}
	}
	selected := map[string]bool{}
	for _, entry := range lock.entries {
		if entry.pkg == name && entry.release && entry.resolved == installed {
			for _, descriptor := range entry.descriptors {
				selected[descriptor] = true
			}
		}
	}
	dev := false
	for _, entry := range lock.entries {
		for dep, spec := range entry.Dependencies {
			descriptor := berryDescriptor(dep, spec)
			if !selected[descriptor] {
				continue
			}
			workspace, ok := entry.workspace()
			if !ok {
				return false
			}
			sections := berrySections(manifests[workspace], dep, descriptor)
			if len(sections) != 1 || sections[0] != "devDependencies" {
				return false
			}
			dev = true
		}
	}
	return dev
}

var rangeOperator = regexp.MustCompile(`^(\^|~|>=|<=|>|<|=)?v?(\d+|[xX*])(?:\.(\d+|[xX*]))?(?:\.(\d+|[xX*]))?$`)

// rangeAccepts tells whether an npm range accepts a release. A form it does
// not know, such as a hyphen range, a tag or a prerelease, counts as not
// accepting it: the fix then pins the target, which is right either way.
func rangeAccepts(rng string, target version) bool {
	for _, alternative := range strings.Split(rng, "||") {
		fields := strings.Fields(alternative)
		accepted := len(fields) > 0
		for _, field := range fields {
			accepted = accepted && comparatorAccepts(field, target)
		}
		if accepted {
			return true
		}
	}
	return false
}

func comparatorAccepts(text string, target version) bool {
	match := rangeOperator.FindStringSubmatch(text)
	if match == nil {
		return false
	}
	// given is how many leading numbers are set: 2 for "1.2" and "1.2.x".
	var nums [3]int
	given := 0
	for given < 3 {
		n, err := strconv.Atoi(match[given+2])
		if err != nil {
			break
		}
		nums[given] = n
		given++
	}
	low := version{nums[0], nums[1], nums[2]}
	// after is the first release past the ones the first n numbers name.
	after := func(n int) version {
		switch n {
		case 1:
			return version{low.major + 1, 0, 0}
		case 2:
			return version{low.major, low.minor + 1, 0}
		default:
			return version{low.major, low.minor, low.patch + 1}
		}
	}
	if given == 0 {
		return match[1] != "<" && match[1] != ">"
	}
	high := after(given)
	switch match[1] {
	case ">=":
		return !target.less(low)
	case ">":
		return !target.less(high)
	case "<":
		return target.less(low)
	case "<=":
		return target.less(high)
	case "~":
		high = after(min(given, 2))
	case "^":
		// Up to the first number that is not zero.
		fixed := 1
		for fixed < given && nums[fixed-1] == 0 {
			fixed++
		}
		high = after(fixed)
	}
	return !target.less(low) && target.less(high)
}

// rangePrefix keeps the style of a "^" or "~" range. Any other is replaced
// with the exact release.
func rangePrefix(rng string) string {
	if rng != "" && (rng[0] == '^' || rng[0] == '~') {
		return rng[:1]
	}
	return ""
}

func berryManager(manifest map[string]any) (version, pnpmDigest, error) {
	spec, _ := manifest["packageManager"].(string)
	name, rest, _ := strings.Cut(spec, "@")
	text, _, _ := strings.Cut(rest, "+")
	parsed, ok := parseVersion(text)
	if name != "yarn" || !ok {
		return version{}, pnpmDigest{}, fmt.Errorf("package.json does not name a yarn release in packageManager")
	}
	if parsed.less(berryMinimum) {
		return version{}, pnpmDigest{}, fmt.Errorf("package.json names yarn %s in packageManager, and the bot needs %s or later for this lockfile", parsed, berryMinimum)
	}
	digest, err := pnpmManagerDigest(manifest)
	if err != nil {
		return version{}, pnpmDigest{}, fmt.Errorf("package.json pins yarn with a digest the bot cannot check")
	}
	return parsed, digest, nil
}

// commandPlugins are the official plugins that only add commands. The bot
// leaves them out, and it does not run any other plugin.
var commandPlugins = regexp.MustCompile(`(?:^|[/-])plugin-(?:interactive-tools|workspace-tools|version|stage|typescript)(?:\.c?js)?$`)

// berryConfig is the yarn configuration a fix runs with: the project's own,
// without the parts that run code from the repository. Nothing is linked for
// use, so the fastest linker is chosen.
func berryConfig(root, cwd string) (string, error) {
	config := map[string]any{}
	path := filepath.Join(cwd, yarnRCName)
	if _, err := os.Lstat(path); err == nil {
		if err := repoFile(root, path); err != nil {
			return "", err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if err := yaml.Unmarshal(data, &config); err != nil {
			return "", fmt.Errorf("%s cannot be read", yarnRCName)
		}
		if config == nil {
			config = map[string]any{}
		}
	}
	plugins, _ := config["plugins"].([]any)
	for _, plugin := range plugins {
		name, _ := plugin.(string)
		if fields, ok := plugin.(map[string]any); ok {
			name, _ = fields["path"].(string)
		}
		if !commandPlugins.MatchString(name) {
			return "", fmt.Errorf("%s uses the plugin %q, which the bot does not run", yarnRCName, name)
		}
	}
	for _, key := range []string{"plugins", "yarnPath", "enableConstraintsChecks", "cacheFolder"} {
		delete(config, key)
	}
	config["nodeLinker"] = "pnp"
	config["enableScripts"] = false
	config["enableGlobalCache"] = true
	config["enableTelemetry"] = false
	out, err := yaml.Marshal(config)
	return string(out), err
}

// berryCommitsInstall tells whether the repository commits what yarn installs
// ("zero-installs"). A fix would have to commit those files as well.
func berryCommitsInstall(cwd string) bool {
	out, err := gitText(cwd, "ls-files", "--", ".pnp.cjs", ".pnp.loader.mjs", ".yarn/cache", ".yarn/unplugged")
	return err == nil && strings.TrimSpace(out) != ""
}

// berryProject is what planning and the fix both read, and every check that
// needs no yarn, so that a project the fix would refuse is reported when the
// alerts are read.
type berryProject struct {
	lock      berryLockfile
	manifests map[string]map[string]any
	yarn      version
	digest    pnpmDigest
	config    string
}

func readBerryProject(root, cwd string) (berryProject, error) {
	var project berryProject
	lockPath := filepath.Join(cwd, "yarn.lock")
	if err := repoFile(root, lockPath); err != nil {
		return project, err
	}
	text, err := os.ReadFile(lockPath)
	if err != nil {
		return project, err
	}
	if project.lock, err = parseBerryLock(string(text)); err != nil {
		return project, err
	}
	if project.manifests, err = berryManifests(root, cwd, project.lock); err != nil {
		return project, err
	}
	if project.yarn, project.digest, err = berryManager(project.manifests["."]); err != nil {
		return project, err
	}
	if berryCommitsInstall(cwd) {
		return project, fmt.Errorf("the repository commits the yarn cache or .pnp.cjs, which the bot does not update")
	}
	project.config, err = berryConfig(root, cwd)
	return project, err
}

func rawsFromBerry(pkg, installedText string, installed version, fixes []version, path, vulnID, root string) ([]raw, string) {
	directory := alertDirectory(path)
	project, err := readBerryProject(root, modulePathJoin(root, directory))
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + path + ": " + err.Error()
	}
	if !versionListed(project.lock.versions(pkg), installed) {
		return nil, "skip " + vulnID + ": installed version " + installed.String() + " is not in " + path
	}
	if berryDevOnly(project.lock, project.manifests, pkg, installed) {
		return nil, "skip " + vulnID + ": " + pkg + " is a dev dependency"
	}
	current := map[string]version{directory: installed}
	found := candidates("yarn", pkg, current, fixes, vulnID, false)
	for _, item := range found {
		if _, err := planBerryUpdate(project.lock, project.manifests, pkg, item.target, item.action); err != nil {
			return nil, attentionPrefix + pkg + " " + installedText + ": the bot cannot update it: " + err.Error()
		}
	}
	return found, policyNote(pkg, installedText, current, fixes, false, len(found) > 0)
}

// verifyBerryLock checks the lockfile after the fix: the format is the same,
// every descriptor of a moved copy is gone or at the target, no other version
// of the package came or went, and every other descriptor resolves as before.
// The only new descriptors are of the package itself and what the target
// release depends on.
func verifyBerryLock(before, after berryLockfile, name string, target version, moved []version) error {
	for key, value := range before.metadata {
		if after.metadata[key] != value {
			return fmt.Errorf("yarn changed the format of the lockfile")
		}
	}
	if !versionListed(after.versions(name), target) {
		return fmt.Errorf("%s %s is not in the lockfile after the upgrade", name, target)
	}
	for _, current := range moved {
		if versionListed(after.versions(name), current) {
			return fmt.Errorf("%s %s is still in the lockfile", name, current)
		}
	}
	for _, current := range before.versions(name) {
		if !versionListed(moved, current) && !versionListed(after.versions(name), current) {
			return fmt.Errorf("%s %s was removed from the lockfile", name, current)
		}
	}
	for _, current := range after.versions(name) {
		if current != target && !versionListed(before.versions(name), current) {
			return fmt.Errorf("%s %s was added to the lockfile", name, current)
		}
	}
	wanted := map[string]string{}
	for _, entry := range before.entries {
		resolution := entry.Resolution
		if entry.pkg == name && entry.release && versionListed(moved, entry.resolved) {
			resolution = name + "@npm:" + target.String()
		}
		for _, descriptor := range entry.descriptors {
			wanted[descriptor] = resolution
		}
	}
	// What the target release brings in, through any package.
	entries := map[string]berryEntry{}
	for _, entry := range after.entries {
		for _, descriptor := range entry.descriptors {
			entries[descriptor] = entry
		}
	}
	brought := map[string]bool{}
	var walk func(entry berryEntry)
	walk = func(entry berryEntry) {
		for dep, spec := range entry.Dependencies {
			descriptor := berryDescriptor(dep, spec)
			if brought[descriptor] {
				continue
			}
			brought[descriptor] = true
			walk(entries[descriptor])
		}
	}
	for _, entry := range after.entries {
		if entry.pkg == name && entry.release && entry.resolved == target {
			walk(entry)
		}
	}
	now := after.resolutions()
	for _, descriptor := range sortedKeys(stringSet(now)) {
		want, known := wanted[descriptor]
		dep, _, _ := splitBerry(descriptor)
		switch {
		case known && now[descriptor] != want:
			return fmt.Errorf("%s resolves to %s, not %s", descriptor, now[descriptor], want)
		case !known && dep == name && now[descriptor] != name+"@npm:"+target.String():
			return fmt.Errorf("%s resolves to %s, not %s", descriptor, now[descriptor], target)
		case !known && dep != name && !brought[descriptor]:
			return fmt.Errorf("%s was added to the lockfile", descriptor)
		}
	}
	return nil
}

func (p berryPlan) sortedSpecs() []berrySpec {
	out := make([]berrySpec, 0, len(p.specs))
	for spec := range p.specs {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].workspace != out[j].workspace {
			return out[i].workspace < out[j].workspace
		}
		return out[i].section < out[j].section
	})
	return out
}
