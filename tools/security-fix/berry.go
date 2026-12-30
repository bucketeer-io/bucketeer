package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// A lockfile from yarn 2 or later ("berry") is YAML, and maps each descriptor,
// such as "a@npm:^1.2.0", to one release. A fix moves the descriptors of the
// vulnerable copy to the target. One whose range accepts the target only
// changes in the lockfile (see lockTarget). For any other the package.json
// spec or a resolution is changed first. Yarn resolves the target release and
// writes the lockfile, and the result is checked against the one from before.

const yarnRCName = ".yarnrc.yml"

// berryMinimum is the first yarn with the --mode option of yarn install, which
// the fix needs to never build a package.
var berryMinimum = version{3, 0, 0}

type berryEntry struct {
	Version      string            `yaml:"version"`
	Resolution   string            `yaml:"resolution"`
	Dependencies map[string]string `yaml:"dependencies"`
	// Other is every other field, such as the peer dependencies and the
	// checksum.
	Other map[string]any `yaml:",inline"`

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

// localSources are the protocols yarn fetches without running code. "exec:"
// runs a script of the repository, and a git dependency is built from its
// sources, both while fetching.
var localSources = regexp.MustCompile(`^(?:npm|workspace|patch|link|portal|file):`)

// remoteTarball matches a dependency that is a plain archive.
var remoteTarball = regexp.MustCompile(`^https?://[^#]+\.(?:tgz|tar\.gz)(?:[?#].*)?$`)

// runsCode names an entry yarn would run code to fetch, if there is one.
func (l berryLockfile) runsCode() (string, bool) {
	for _, entry := range l.entries {
		if !localSources.MatchString(entry.source) && !remoteTarball.MatchString(entry.source) {
			return entry.Resolution, true
		}
	}
	return "", false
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
	// locked are the descriptors the lockfile maps to the target.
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
				return berryPlan{}, notFromRegistry(name, installed)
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

func notFromRegistry(name string, installed version) error {
	return fmt.Errorf("%s %s is patched, or does not come from the registry", name, installed)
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

// berryConfigs is the yarn configuration a fix runs with, by directory. Yarn
// reads a file in the project and in every directory above it, so each of them
// up to the root of the repository gets its own copy, and yarn combines them
// as it does the originals. The project always has one.
func berryConfigs(root, cwd string) (map[string]string, error) {
	top, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	dir, err := insideRepo(root, cwd)
	if err != nil {
		return nil, err
	}
	configs := map[string]string{}
	cacheKnown := false
	for project := true; ; project = false {
		path := filepath.Join(dir, yarnRCName)
		config, err := readBerryConfig(top, path)
		if err != nil {
			return nil, err
		}
		// The closest file that names the cache decides where it is.
		if cache, ok := config["cacheFolder"]; ok && !cacheKnown {
			cacheKnown = true
			if err := berryCacheUntracked(top, dir, cache); err != nil {
				return nil, err
			}
		}
		if config != nil || project {
			if configs[dir], err = safeBerryConfig(relPath(top, path), config); err != nil {
				return nil, err
			}
		}
		if dir == top {
			return configs, nil
		}
		dir = filepath.Dir(dir)
	}
}

// readBerryConfig reads one configuration file. It is nil without one.
func readBerryConfig(root, path string) (map[string]any, error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	if err := repoFile(root, path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	config := map[string]any{}
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("%s cannot be read", relPath(root, path))
	}
	return config, nil
}

// safeBerryConfig leaves out the parts of a configuration that run code from
// the repository. Nothing is linked for use, so the fastest linker is chosen.
func safeBerryConfig(path string, config map[string]any) (string, error) {
	plugins, ok := config["plugins"].([]any)
	if !ok && config["plugins"] != nil {
		return "", fmt.Errorf("%s has a list of plugins the bot cannot read", path)
	}
	for _, plugin := range plugins {
		name, _ := plugin.(string)
		if fields, ok := plugin.(map[string]any); ok {
			name, _ = fields["path"].(string)
		}
		if !commandPlugins.MatchString(name) {
			return "", fmt.Errorf("%s uses the plugin %q, which the bot does not run", path, name)
		}
	}
	safe := map[string]any{}
	for key, value := range config {
		switch key {
		case "plugins", "yarnPath", "enableConstraintsChecks", "cacheFolder":
		default:
			safe[key] = value
		}
	}
	safe["nodeLinker"] = "pnp"
	safe["enableScripts"] = false
	safe["enableGlobalCache"] = true
	safe["enableTelemetry"] = false
	out, err := yaml.Marshal(safe)
	return string(out), err
}

const berryCommitted = "the repository commits the yarn cache or .pnp.cjs, which the bot does not update"

// berryCacheUntracked refuses a cacheFolder setting, which is relative to the
// directory of its file, when the repository commits what is in it.
func berryCacheUntracked(root, dir string, setting any) error {
	folder, ok := setting.(string)
	if !ok || strings.Contains(folder, "${") {
		return fmt.Errorf("the bot cannot tell whether the cacheFolder of yarn is committed")
	}
	folder = filepath.FromSlash(folder)
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(dir, folder)
	}
	rel, err := filepath.Rel(root, folder)
	if err != nil || !filepath.IsLocal(rel) {
		return nil // Outside the repository.
	}
	out, err := gitText(root, "--literal-pathspecs", "ls-files", "--", rel)
	if err != nil {
		return err
	}
	if out != "" {
		return errors.New(berryCommitted)
	}
	return nil
}

// berryCommitsInstall tells whether the repository commits what yarn installs
// ("zero-installs"), in the places yarn uses by default. A fix would have to
// commit those files as well.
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
	configs   map[string]string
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
	if entry, found := project.lock.runsCode(); found {
		return project, fmt.Errorf("yarn runs code to fetch %s, which the bot does not allow", entry)
	}
	if project.manifests, err = berryManifests(root, cwd, project.lock); err != nil {
		return project, err
	}
	if project.yarn, project.digest, err = berryManager(project.manifests["."]); err != nil {
		return project, err
	}
	if berryCommitsInstall(cwd) {
		return project, errors.New(berryCommitted)
	}
	project.configs, err = berryConfigs(root, cwd)
	return project, err
}

func rawsFromBerry(pkg, installedText string, installed version, fixes []version, path, vulnID, root string) ([]raw, string) {
	directory := alertDirectory(path)
	project, err := readBerryProject(root, modulePathJoin(root, directory))
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + path + ": " + err.Error()
	}
	// Trivy reports a patched copy, or one from elsewhere, by its version.
	for _, entry := range project.lock.entries {
		if current, ok := parseVersion(entry.Version); ok && entry.pkg == pkg && !entry.release && current == installed {
			return nil, attentionPrefix + pkg + " " + installedText + ": the bot cannot update it: " + notFromRegistry(pkg, installed).Error()
		}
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

// reach lists every descriptor the dependencies of the given entries lead to.
// A resolution can replace the range a package asks for. The lockfile then has
// no such descriptor, and every one of that package counts.
func (l berryLockfile) reach(from []berryEntry) map[string]bool {
	byDescriptor := map[string]berryEntry{}
	byName := map[string][]string{}
	for _, entry := range l.entries {
		for _, descriptor := range entry.descriptors {
			byDescriptor[descriptor] = entry
			dep, _, _ := splitBerry(descriptor)
			byName[dep] = append(byName[dep], descriptor)
		}
	}
	reached := map[string]bool{}
	for len(from) > 0 {
		entry := from[len(from)-1]
		from = from[:len(from)-1]
		for dep, spec := range entry.Dependencies {
			descriptors := []string{berryDescriptor(dep, spec)}
			if _, ok := byDescriptor[descriptors[0]]; !ok {
				descriptors = byName[dep]
			}
			for _, descriptor := range descriptors {
				if !reached[descriptor] {
					reached[descriptor] = true
					from = append(from, byDescriptor[descriptor])
				}
			}
		}
	}
	return reached
}

// verifyBerryLock checks the lockfile after the fix:
//   - the format is the same;
//   - the target is installed, no moved copy is left, and no other version of
//     the package came or went;
//   - every other descriptor resolves as before. The only new ones are of the
//     package itself and what the target release depends on, and the only ones
//     gone are of moved copies and what those depended on;
//   - every other package asks for the same dependencies, but for the specs
//     the plan changes, and nothing else about it is different.
func verifyBerryLock(before, after berryLockfile, name string, target version, plan berryPlan) error {
	for key, value := range before.metadata {
		if after.metadata[key] != value {
			return fmt.Errorf("yarn changed the format of the lockfile")
		}
	}
	if !versionListed(after.versions(name), target) {
		return fmt.Errorf("%s %s is not in the lockfile after the upgrade", name, target)
	}
	for _, current := range plan.moved {
		if versionListed(after.versions(name), current) {
			return fmt.Errorf("%s %s is still in the lockfile", name, current)
		}
	}
	for _, current := range before.versions(name) {
		if !versionListed(plan.moved, current) && !versionListed(after.versions(name), current) {
			return fmt.Errorf("%s %s was removed from the lockfile", name, current)
		}
	}
	for _, current := range after.versions(name) {
		if current != target && !versionListed(before.versions(name), current) {
			return fmt.Errorf("%s %s was added to the lockfile", name, current)
		}
	}

	fixed := name + "@npm:" + target.String()
	var movedEntries, targetEntries []berryEntry
	movedDescriptors := map[string]bool{}
	for _, entry := range before.entries {
		if entry.pkg == name && entry.release && versionListed(plan.moved, entry.resolved) {
			movedEntries = append(movedEntries, entry)
			for _, descriptor := range entry.descriptors {
				movedDescriptors[descriptor] = true
			}
		}
	}
	entriesAfter := map[string]berryEntry{}
	for _, entry := range after.entries {
		entriesAfter[entry.Resolution] = entry
		if entry.Resolution == fixed {
			targetEntries = append(targetEntries, entry)
		}
	}
	obsolete, brought := before.reach(movedEntries), after.reach(targetEntries)
	was, now := before.resolutions(), after.resolutions()
	for _, descriptor := range sortedKeys(stringSet(was)) {
		want := was[descriptor]
		if movedDescriptors[descriptor] {
			want = fixed
		}
		got, ok := now[descriptor]
		if !ok && !movedDescriptors[descriptor] && !obsolete[descriptor] {
			return fmt.Errorf("%s was removed from the lockfile", descriptor)
		}
		if ok && got != want {
			return fmt.Errorf("%s resolves to %s, not %s", descriptor, got, want)
		}
	}
	for _, descriptor := range sortedKeys(stringSet(now)) {
		if _, known := was[descriptor]; known {
			continue
		}
		dep, _, _ := splitBerry(descriptor)
		if dep == name && now[descriptor] != fixed {
			return fmt.Errorf("%s resolves to %s, not %s", descriptor, now[descriptor], fixed)
		}
		if dep != name && !brought[descriptor] {
			return fmt.Errorf("%s was added to the lockfile", descriptor)
		}
	}
	for _, entry := range before.entries {
		next, ok := entriesAfter[entry.Resolution]
		if !ok {
			continue // Gone, which is checked by its descriptors.
		}
		// A linked directory keeps its resolution when its version changes.
		if next.Version != entry.Version {
			return fmt.Errorf("the version of %s changed", entry.Resolution)
		}
		names := stringSet(entry.Dependencies)
		for dep := range next.Dependencies {
			names[dep] = true
		}
		for _, dep := range sortedKeys(names) {
			want, have := entry.Dependencies[dep], next.Dependencies[dep]
			if want == have || dep == name && plan.changesSpec(entry, have) {
				continue
			}
			return fmt.Errorf("%s asks for %s %q, not %q", entry.Resolution, dep, have, want)
		}
		fields := stringSetOf(entry.Other)
		for field := range next.Other {
			fields[field] = true
		}
		for _, field := range sortedKeys(fields) {
			want, had := entry.Other[field]
			if field == "checksum" && !had {
				continue // Yarn adds a missing one when it fetches the package.
			}
			if !reflect.DeepEqual(want, next.Other[field]) {
				return fmt.Errorf("the %s of %s changed", field, entry.Resolution)
			}
		}
	}
	return nil
}

// changesSpec tells whether the plan gives a workspace project this spec.
func (p berryPlan) changesSpec(entry berryEntry, spec string) bool {
	workspace, ok := entry.workspace()
	if !ok {
		return false
	}
	for _, section := range directSections {
		planned, ok := p.specs[berrySpec{workspace, section}]
		if ok && berryDescriptor("", planned) == berryDescriptor("", spec) {
			return true
		}
	}
	return false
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
