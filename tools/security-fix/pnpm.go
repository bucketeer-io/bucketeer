package main

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// pnpm lockfiles are read with a YAML parser and never edited by hand: pnpm
// itself writes the lockfile, from a package.json spec (direct dependencies)
// or from an override (transitive ones), and the result is checked against
// the lockfile from before.

const pnpmLockName = "pnpm-lock.yaml"

// pnpmWorkspaceOverrides is the first pnpm that reads overrides from
// pnpm-workspace.yaml.
var pnpmWorkspaceOverrides = version{10, 5, 0}

type pnpmDep struct {
	Specifier string `yaml:"specifier"`
	Version   string `yaml:"version"`
}

type pnpmImporter struct {
	Dependencies         map[string]pnpmDep `yaml:"dependencies"`
	DevDependencies      map[string]pnpmDep `yaml:"devDependencies"`
	OptionalDependencies map[string]pnpmDep `yaml:"optionalDependencies"`
}

func (i pnpmImporter) sections() map[string]map[string]pnpmDep {
	return map[string]map[string]pnpmDep{
		"dependencies":         i.Dependencies,
		"devDependencies":      i.DevDependencies,
		"optionalDependencies": i.OptionalDependencies,
	}
}

type pnpmPackage struct {
	Dependencies         map[string]string `yaml:"dependencies"`
	OptionalDependencies map[string]string `yaml:"optionalDependencies"`
	PeerDependencies     map[string]string `yaml:"peerDependencies"`
}

type pnpmLockFile struct {
	LockfileVersion  string                  `yaml:"lockfileVersion"`
	PnpmfileChecksum string                  `yaml:"pnpmfileChecksum"`
	Overrides        map[string]string       `yaml:"overrides"`
	Importers        map[string]pnpmImporter `yaml:"importers"`
	// A lockfile 6 of a single project lists its dependencies at the top.
	Single    pnpmImporter           `yaml:",inline"`
	Packages  map[string]pnpmPackage `yaml:"packages"`
	Snapshots map[string]pnpmPackage `yaml:"snapshots"`
}

// pnpmLock is a parsed lockfile: the workspace projects (importers) and the
// installed packages, each with the packages it depends on.
type pnpmLock struct {
	version   string
	pnpmfile  bool
	overrides map[string]string
	importers map[string]pnpmImporter
	// nodes are the installed packages by key, name@version with the peer
	// suffix pnpm adds, such as "a@1.0.0(b@2.0.0)".
	nodes map[string]pnpmPackage
	// snapshots are the keys of nodes the lockfile lists with their
	// dependencies. In lockfile 9 a node can also stand for a package that
	// has no snapshot under that exact key, and then says nothing about
	// what such a snapshot would depend on.
	snapshots map[string]bool
	// peers are the peer dependencies each package declares, by name@version.
	peers map[string]map[string]bool
}

// parsePnpmLock reads lockfile 9 (pnpm 9 and 10) and 6 (pnpm 8). Lockfile 9
// keeps the dependencies of each package under snapshots, and 6 under
// packages, with a leading slash in the key.
func parsePnpmLock(text string) (pnpmLock, error) {
	// pnpm 10 can put an environment lockfile, for the package manager
	// itself, in a document before the project's own.
	decoder := yaml.NewDecoder(strings.NewReader(text))
	var file pnpmLockFile
	found := false
	for {
		var doc pnpmLockFile
		err := decoder.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return pnpmLock{}, fmt.Errorf("the pnpm lockfile cannot be read")
		}
		file, found = doc, true
	}
	if !found {
		return pnpmLock{}, fmt.Errorf("the pnpm lockfile is empty")
	}
	lock := pnpmLock{
		version: file.LockfileVersion, pnpmfile: file.PnpmfileChecksum != "", overrides: file.Overrides,
		importers: file.Importers, nodes: map[string]pnpmPackage{}, snapshots: map[string]bool{}, peers: map[string]map[string]bool{},
	}
	switch {
	case strings.HasPrefix(file.LockfileVersion, "9."):
		for key, node := range file.Snapshots {
			lock.nodes[key] = node
			lock.snapshots[key] = true
		}
		// A package with no dependencies can be left out of snapshots.
		for key := range file.Packages {
			if _, ok := lock.nodes[key]; !ok {
				lock.nodes[key] = pnpmPackage{}
			}
		}
	case strings.HasPrefix(file.LockfileVersion, "6."):
		for key, node := range file.Packages {
			lock.nodes[strings.TrimPrefix(key, "/")] = node
			lock.snapshots[strings.TrimPrefix(key, "/")] = true
		}
		if len(lock.importers) == 0 {
			lock.importers = map[string]pnpmImporter{".": file.Single}
		}
	default:
		return pnpmLock{}, fmt.Errorf("unsupported pnpm lockfile version %q", file.LockfileVersion)
	}
	for key, node := range file.Packages {
		name, ver, _ := splitPnpmKey(key)
		for peer := range node.PeerDependencies {
			base := name + "@" + ver
			if lock.peers[base] == nil {
				lock.peers[base] = map[string]bool{}
			}
			lock.peers[base][peer] = true
		}
	}
	return lock, nil
}

// splitPnpmKey splits a package key such as "/@a/b@1.2.3(c@4.0.0)" into its
// name, its version text and its peer suffix. The version can be a
// prerelease or a local path.
func splitPnpmKey(key string) (string, string, string) {
	key = strings.TrimPrefix(key, "/")
	peers := ""
	if i := strings.Index(key, "("); i >= 0 {
		key, peers = key[:i], key[i:]
	}
	name, ver, ok := splitDescriptor(key)
	if !ok {
		return key, "", peers
	}
	return name, ver, peers
}

// pnpmRef reads what a dependency listed as dep resolves to: "1.2.3(p@1.0.0)"
// is dep itself, "other@1.2.3", "7zip-bin@5.2.0" or "npm:other@1.2.3" is an alias, and
// "link:../a" a workspace project.
func pnpmRef(dep, ref string) (string, string) {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "npm:"), "/")
	if i := strings.Index(ref, "("); i >= 0 {
		ref = ref[:i]
	}
	// A plain version has no "@", so only an alias splits; an alias may
	// name a package that starts with a digit, such as 7zip-bin@5.2.0.
	if ref == "" || strings.Contains(ref, ":") {
		return dep, ref
	}
	if pkg, ver, ok := splitDescriptor(ref); ok {
		return pkg, ver
	}
	return dep, ref
}

// topPeers lists the peers of a peer suffix, without the peers nested in
// them: "(a@1.0.0(b@2.0.0))(c@3.0.0)" is a@1.0.0 and c@3.0.0.
func topPeers(suffix string) []string {
	var out []string
	depth, start := 0, 0
	for i, char := range suffix {
		switch char {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			depth--
			if depth == 0 {
				peer := suffix[start:i]
				if j := strings.Index(peer, "("); j >= 0 {
					peer = peer[:j]
				}
				out = append(out, peer)
			}
		}
	}
	return out
}

// versions lists every installed release of name, lowest first.
func (l pnpmLock) versions(name string) []version {
	seen := map[version]bool{}
	var out []version
	for key := range l.nodes {
		pkg, ver, _ := splitPnpmKey(key)
		parsed, ok := parseVersion(ver)
		if pkg == name && ok && !seen[parsed] {
			seen[parsed] = true
			out = append(out, parsed)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].less(out[j]) })
	return out
}

// installed lists every installed version text of name, a prerelease or a
// local path included.
func (l pnpmLock) installed(name string) map[string]bool {
	out := map[string]bool{}
	for key := range l.nodes {
		if pkg, ver, _ := splitPnpmKey(key); pkg == name {
			out[ver] = true
		}
	}
	return out
}

func (l pnpmLock) hasVersion(name string, want version) bool {
	return versionListed(l.versions(name), want)
}

// pnpmEdge is one dependency that is name, or is listed as name: from
// another package, or from a workspace project (importer) and one of its
// package.json sections.
type pnpmEdge struct {
	// parent is the full package key, peers included, or "importer <id>
	// <section>" for a workspace project.
	parent        string
	parentName    string
	parentVersion string
	importer      string
	section       string
	// dep is the key the dependency is listed under. An override matches it.
	dep string
	// pkg and ver are what it resolves to; release is set when that is name
	// at a release, which resolved then holds.
	pkg      string
	ver      string
	release  bool
	resolved version
	// viaPeer is set when name is a peer the parent declares, resolved to
	// the copy its key names. Such a variant follows that copy.
	viaPeer bool
}

func (e pnpmEdge) ref() string { return e.pkg + "@" + e.ver }

func (e pnpmEdge) follows(versions []version) bool {
	return e.viaPeer && versionListed(versions, e.resolved)
}

func (l pnpmLock) edges(name string) []pnpmEdge {
	var out []pnpmEdge
	add := func(edge pnpmEdge) {
		if edge.dep != name && edge.pkg != name {
			return
		}
		edge.release = false
		if edge.pkg == name {
			edge.resolved, edge.release = parseVersion(edge.ver)
		}
		out = append(out, edge)
	}
	for key, node := range l.nodes {
		parentName, parentVersion, peers := splitPnpmKey(key)
		for _, deps := range []map[string]string{node.Dependencies, node.OptionalDependencies} {
			for dep, raw := range deps {
				pkg, ver := pnpmRef(dep, raw)
				edge := pnpmEdge{parent: key, parentName: parentName, parentVersion: parentVersion, dep: dep, pkg: pkg, ver: ver}
				edge.viaPeer = dep == name && pkg == name && l.peers[parentName+"@"+parentVersion][name] &&
					containsString(topPeers(peers), name+"@"+ver)
				add(edge)
			}
		}
	}
	for id, importer := range l.importers {
		for section, deps := range importer.sections() {
			for dep, entry := range deps {
				pkg, ver := pnpmRef(dep, entry.Version)
				add(pnpmEdge{parent: "importer " + id + " " + section, importer: id, section: section, dep: dep, pkg: pkg, ver: ver})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].parent != out[j].parent {
			return out[i].parent < out[j].parent
		}
		return out[i].dep < out[j].dep
	})
	return out
}

// devOnly is the yarn rule for pnpm: the installed copy is only in the
// devDependencies of workspace projects, and no package depends on it.
func (l pnpmLock) devOnly(name string, installed version) bool {
	dev := false
	for _, edge := range l.edges(name) {
		if !edge.release || edge.resolved != installed {
			continue
		}
		if edge.importer == "" || edge.section != "devDependencies" {
			return false
		}
		dev = true
	}
	return dev
}

// pnpmManagerVersion reads the pnpm version package.json pins in
// packageManager, such as "pnpm@10.5.2+sha512.abc". The digest after the
// "+" is read by pnpmManagerDigest and checked before pnpm runs.
func pnpmManagerVersion(manifest map[string]any) (version, error) {
	spec, _ := manifest["packageManager"].(string)
	name, rest, ok := strings.Cut(spec, "@")
	if !ok || name != "pnpm" {
		return version{}, fmt.Errorf("package.json does not name a pnpm version in packageManager")
	}
	rest, _, _ = strings.Cut(rest, "+")
	parsed, ok := parseVersion(rest)
	if !ok {
		return version{}, fmt.Errorf("package.json does not name a pnpm release in packageManager")
	}
	return parsed, nil
}

// pnpmDigest is the hash packageManager may pin after the version, as in
// "pnpm@10.5.2+sha512.<hex>": Corepack's check of the release tarball.
type pnpmDigest struct {
	algorithm, hex string
}

var pnpmDigestHashes = map[string]func() hash.Hash{
	"sha1": sha1.New, "sha224": sha256.New224, "sha256": sha256.New,
	"sha384": sha512.New384, "sha512": sha512.New,
}

var lowerHex = regexp.MustCompile(`^[0-9a-f]+$`)

// pnpmManagerDigest reads the digest of packageManager. A digest the bot
// cannot check is refused, so a pinned release is never run unchecked.
func pnpmManagerDigest(manifest map[string]any) (pnpmDigest, error) {
	spec, _ := manifest["packageManager"].(string)
	_, pinned, ok := strings.Cut(spec, "+")
	if !ok {
		return pnpmDigest{}, nil
	}
	algorithm, value, _ := strings.Cut(pinned, ".")
	newHash, known := pnpmDigestHashes[algorithm]
	if !known || !lowerHex.MatchString(value) || len(value) != 2*newHash().Size() {
		return pnpmDigest{}, fmt.Errorf("package.json pins pnpm with a digest the bot cannot check")
	}
	return pnpmDigest{algorithm, value}, nil
}

// check compares the tarball with the digest, if one is pinned.
func (d pnpmDigest) check(tarball []byte) error {
	if d.algorithm == "" {
		return nil
	}
	h := pnpmDigestHashes[d.algorithm]()
	h.Write(tarball)
	if hex.EncodeToString(h.Sum(nil)) != d.hex {
		return fmt.Errorf("the pnpm tarball does not match the %s digest in packageManager", d.algorithm)
	}
	return nil
}

// usesPnpmfile tells whether the project has pnpm hooks. The bot never runs
// them, and a lockfile resolved without them would not match.
func usesPnpmfile(dir string, lock pnpmLock) bool {
	if lock.pnpmfile {
		return true
	}
	for _, name := range []string{".pnpmfile.cjs", ".pnpmfile.mjs"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func rawsFromPnpm(pkg, installedText string, fixes []version, path, vulnID, root string) ([]raw, string) {
	if !npmName.MatchString(pkg) {
		return nil, attentionPrefix + vulnID + ": unexpected npm package " + pkg
	}
	directory := alertDirectory(path)
	dir := filepath.Join(root, filepath.FromSlash(directory))
	// Nothing is read through a link, or outside the repository.
	lockPath := filepath.Join(root, filepath.FromSlash(path))
	for _, file := range []string{filepath.Join(dir, "package.json"), lockPath} {
		if _, err := os.Lstat(file); err != nil {
			continue
		}
		if err := repoFile(root, file); err != nil {
			return nil, attentionPrefix + vulnID + ": " + err.Error()
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + directory + " has no package.json"
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, attentionPrefix + vulnID + ": " + directory + "/package.json cannot be read"
	}
	installed, ok := parseVersion(installedText)
	if !ok {
		return nil, attentionPrefix + vulnID + ": installed version " + installedText + " is not a release"
	}
	text, err := os.ReadFile(lockPath)
	if err != nil {
		return nil, "skip " + vulnID + ": " + pkg + " is not in " + path
	}
	lock, err := parsePnpmLock(string(text))
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + err.Error()
	}
	// The fix runs the pnpm the repository pins, so a lockfile it cannot
	// rewrite in its own format is not touched.
	pnpmVersion, err := pnpmManagerVersion(manifest)
	if err == nil {
		_, err = pnpmManagerDigest(manifest)
	}
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + directory + "/" + err.Error()
	}
	if usesPnpmfile(dir, lock) {
		return nil, attentionPrefix + vulnID + ": " + directory + " uses a pnpmfile, which the bot does not run"
	}
	if !lock.hasVersion(pkg, installed) {
		return nil, "skip " + vulnID + ": installed version " + installed.String() + " is not in " + path
	}
	// The same rule as yarn: a dev dependency Trivy still reports is also
	// pulled in by another package, which needs the fix. Only a copy nothing
	// else depends on is dev tooling.
	if lock.devOnly(pkg, installed) {
		return nil, "skip " + vulnID + ": " + pkg + " is a dev dependency"
	}
	current := map[string]version{directory: installed}
	found := candidates("pnpm", pkg, current, fixes, vulnID, false)
	// The checks the fix makes before running pnpm only read the lockfile
	// and the overrides, so a fix they refuse is reported now, not left to
	// fail in every run.
	for _, item := range found {
		plan, err := planPnpmUpdate(lock, pkg, item.target, item.action)
		if err == nil {
			_, err = preparePnpmOverrides(root, dir, pnpmVersion, pkg, item.target, plan)
		}
		if err == nil {
			err = checkPnpmDirect(root, dir, plan)
		}
		if err != nil {
			return nil, attentionPrefix + pkg + " " + installedText + ": the bot cannot update it: " + err.Error()
		}
	}
	return found, policyNote(pkg, installedText, current, fixes, false, len(found) > 0)
}

// movableVersions are the installed versions a bump to target fixes: older
// ones that target is the chosen fix for. A patch pull request does not carry
// another copy across a minor.
func movableVersions(installed []version, target version, action string) []version {
	seen := map[version]bool{}
	var out []version
	for _, current := range installed {
		if seen[current] || !current.less(target) {
			continue
		}
		got, gotAction, ok := chooseTarget(current, []version{target}, false)
		if !ok || got != target {
			continue
		}
		if action == "patch" && gotAction != "patch" {
			continue
		}
		seen[current] = true
		out = append(out, current)
	}
	return out
}

type pnpmDirect struct {
	importer, section string
}

type pnpmPlan struct {
	// direct are the workspace projects that list a moving copy themselves.
	// pnpm update moves them through their package.json spec.
	direct []pnpmDirect
	// overrides pin the moving copies other packages pull in, one key per
	// parent so the copies that stay are not moved.
	overrides map[string]string
	moved     []version
}

// pnpmVersionText matches a parent version an override selector can name.
var pnpmVersionText = regexp.MustCompile(`^[0-9A-Za-z.+-]+$`)

func planPnpmUpdate(lock pnpmLock, name string, target version, action string) (pnpmPlan, error) {
	moving := movableVersions(lock.versions(name), target, action)
	if len(moving) == 0 {
		return pnpmPlan{}, fmt.Errorf("%s is not behind %s in the lockfile", name, target)
	}
	edges := lock.edges(name)
	direct := map[pnpmDirect]bool{}
	parents := map[string]bool{}
	for _, edge := range edges {
		if !edge.release || !versionListed(moving, edge.resolved) {
			continue
		}
		if edge.dep != name {
			return pnpmPlan{}, fmt.Errorf("%s is installed under the alias %s", name, edge.dep)
		}
		if edge.importer != "" {
			direct[pnpmDirect{edge.importer, edge.section}] = true
			continue
		}
		// The moving copy is this parent's peer. The package that brings
		// the parent in is pinned instead, and the parent follows it.
		if edge.follows(moving) {
			continue
		}
		parents[edge.parentName] = true
	}
	overrides := map[string]string{}
	for _, parent := range sortedKeys(parents) {
		byName := func(edge pnpmEdge) bool {
			return edge.importer == "" && edge.parentName == parent && edge.dep == name && !edge.follows(moving)
		}
		if pnpmSelectorIsSafe(edges, byName, target, moving) {
			overrides[parent+">"+name] = target.String()
			continue
		}
		// Another version of the parent holds a copy that must stay, so
		// each parent version with a moving copy gets its own key.
		for _, edge := range edges {
			if !byName(edge) || !edge.release || !versionListed(moving, edge.resolved) {
				continue
			}
			parentVersion := edge.parentVersion
			if !pnpmVersionText.MatchString(parentVersion) {
				return pnpmPlan{}, fmt.Errorf("%s>%s would also change another copy, and %s cannot be selected by version", parent, name, parent)
			}
			byVersion := func(other pnpmEdge) bool { return byName(other) && other.parentVersion == parentVersion }
			if !pnpmSelectorIsSafe(edges, byVersion, target, moving) {
				return pnpmPlan{}, fmt.Errorf("%s@%s>%s would also change another copy", parent, parentVersion, name)
			}
			overrides[parent+"@"+parentVersion+">"+name] = target.String()
		}
	}
	plan := pnpmPlan{overrides: overrides, moved: moving}
	for item := range direct {
		plan.direct = append(plan.direct, item)
	}
	sort.Slice(plan.direct, func(i, j int) bool {
		if plan.direct[i].importer != plan.direct[j].importer {
			return plan.direct[i].importer < plan.direct[j].importer
		}
		return plan.direct[i].section < plan.direct[j].section
	})
	if len(plan.direct) == 0 && len(plan.overrides) == 0 {
		return pnpmPlan{}, fmt.Errorf("no dependency selects %s %s", name, target)
	}
	return plan, nil
}

// pnpmSelectorIsSafe tells whether every dependency a selector reaches is a
// moving copy or already at the target. An override pins all of them, so it
// would otherwise downgrade a newer copy, move another release line, or
// replace a fork or a prerelease listed under the same name.
func pnpmSelectorIsSafe(edges []pnpmEdge, selects func(pnpmEdge) bool, target version, moved []version) bool {
	for _, edge := range edges {
		if !selects(edge) {
			continue
		}
		if !edge.release || (edge.resolved != target && !versionListed(moved, edge.resolved)) {
			return false
		}
	}
	return true
}

// overrideTargets reports whether an override key selects name: "name",
// "name@<range>", or "parent>name" with either of those.
func overrideTargets(key, name string) bool {
	pattern := `(?:^|>)` + regexp.QuoteMeta(name) + `(?:@(?:[^>]|>[=\d\s])*)?$`
	return regexp.MustCompile(pattern).MatchString(key)
}

// mergePnpmOverrides adds the pins to the overrides already set. None is
// dropped or loosened: an existing pin of name to a moving version is raised
// to the target, one at or past the target is kept, and any other value for
// a key the fix needs is refused.
func mergePnpmOverrides(existing, pins map[string]string, name string, target version, moved []version) (map[string]string, error) {
	result := map[string]string{}
	for key, value := range existing {
		result[key] = value
		if !overrideTargets(key, name) {
			continue
		}
		if current, ok := parseVersion(value); ok && versionListed(moved, current) {
			result[key] = target.String()
		}
	}
	for _, key := range sortedKeys(stringSet(pins)) {
		old, ok := result[key]
		if !ok || old == pins[key] {
			result[key] = pins[key]
			continue
		}
		current, isVersion := parseVersion(old)
		if !isVersion || current.less(target) {
			return nil, fmt.Errorf("the override %s is already set to %s", key, old)
		}
	}
	return result, nil
}

func stringSet(values map[string]string) map[string]bool {
	set := map[string]bool{}
	for key := range values {
		set[key] = true
	}
	return set
}

// verifyPnpmEdges checks the lockfile after the fix: the target is
// installed, no moved version is left, no version of the package was added
// or removed but those, and every dependency in the lockfile resolves as
// before once each moved copy is read as the target. Dependencies are
// compared by their full snapshot reference, peers included, so a consumer
// cannot switch to another copy or another peer binding of the bumped
// package unnoticed. A package unrelated to the fix may be re-bound by pnpm
// to another copy that was already installed.
//
// A parent key that is gone after the fix, such as a variant that had a
// moved copy as its peer, is not compared itself: every package that used
// it still is, and must now use the variant with the target.
func verifyPnpmEdges(before, after pnpmLock, name string, target version, moved []version) error {
	if !after.hasVersion(name, target) {
		return fmt.Errorf("%s %s is not in the lockfile after the upgrade", name, target)
	}
	for _, current := range moved {
		if current != target && after.hasVersion(name, current) {
			return fmt.Errorf("%s %s is still in the lockfile", name, current)
		}
	}
	beforeInstalled, afterInstalled := before.installed(name), after.installed(name)
	for current := range beforeInstalled {
		parsed, ok := parseVersion(current)
		if ok && (parsed == target || versionListed(moved, parsed)) {
			continue
		}
		if !afterInstalled[current] {
			return fmt.Errorf("%s %s was removed from the lockfile", name, current)
		}
	}
	for current := range afterInstalled {
		if !beforeInstalled[current] && current != target.String() {
			return fmt.Errorf("%s %s was added to the lockfile", name, current)
		}
	}
	rename := pnpmRenamer(name, target, moved)
	// The target release may declare other peers than the copy it replaces,
	// so a reference that pointed at a moved copy is compared without the
	// copy's own peers. Any other reference, one already at the target
	// included, keeps its full form.
	withoutPeers := func(ref string) string {
		if i := strings.Index(ref, "("); i >= 0 {
			return ref[:i]
		}
		return ref
	}
	pointedAtMoved := func(ref string) bool {
		pkg, ver, _ := splitPnpmKey(ref)
		parsed, ok := parseVersion(ver)
		return pkg == name && ok && versionListed(moved, parsed)
	}
	// Writing an override makes pnpm resolve the project again, and it can
	// then point a package that has nothing to do with the fix at another
	// copy of its dependency that is already installed. Which copies it
	// picks is not stable from run to run. That is accepted, and only that:
	// the same dependency, with every package version in the new reference
	// installed before the fix, and the bumped package in neither. A
	// snapshot that is new, such as an installed package with other peers,
	// must itself depend only on what passes the same test, so it cannot
	// bring in a package version that was not there. And the copy it is
	// re-bound to must not lead to the bumped package at all.
	existing := map[string]bool{}
	for key := range before.nodes {
		for _, part := range pnpmRefParts(key) {
			existing[part] = true
		}
	}
	beforeKeys, afterDeps := map[string]bool{}, after.refs()
	// Only a real snapshot: its dependencies are compared below. A node
	// added for a package without one has none to compare.
	for key := range before.snapshots {
		beforeKeys[strings.TrimPrefix(key, "/")] = true
	}
	// installedBefore tells whether a snapshot, and everything it depends
	// on, is made of package versions installed before the fix. A snapshot
	// that was there before is compared with its old self by the caller.
	var installedBefore func(ref string, seen map[string]bool) bool
	installedBefore = func(ref string, seen map[string]bool) bool {
		parts := pnpmRefParts(ref)
		if len(parts) == 0 {
			return false
		}
		// The bumped package first, before any shortcut: a new snapshot
		// must not use it at all, not even a copy that was installed, or
		// it could take a consumer from a moved copy to another version.
		for _, part := range parts {
			if pkg, _, _ := splitPnpmKey(part); pkg == name {
				return false
			}
		}
		if beforeKeys[ref] || seen[ref] {
			return true
		}
		seen[ref] = true
		for _, part := range parts {
			if !existing[part] {
				return false
			}
		}
		deps, ok := afterDeps[ref]
		if !ok {
			return false
		}
		for _, dep := range deps {
			if !installedBefore(dep, seen) {
				return false
			}
		}
		return true
	}
	// reachesBumped tells whether a snapshot of the lockfile after the fix
	// names the bumped package, or depends on it through any package.
	reaches := map[string]bool{}
	var reachesBumped func(ref string) bool
	reachesBumped = func(ref string) bool {
		if found, seen := reaches[ref]; seen {
			return found
		}
		reaches[ref] = false
		found := false
		for _, part := range pnpmRefParts(ref) {
			if pkg, _, _ := splitPnpmKey(part); pkg == name {
				found = true
			}
		}
		for _, dep := range afterDeps[ref] {
			if found {
				break
			}
			found = reachesBumped(dep)
		}
		reaches[ref] = found
		return found
	}
	rebound := func(want, have string) bool {
		wantParts, haveParts := pnpmRefParts(want), pnpmRefParts(have)
		if len(wantParts) == 0 || len(haveParts) == 0 {
			return false
		}
		wantName, _, _ := splitPnpmKey(wantParts[0])
		haveName, _, _ := splitPnpmKey(haveParts[0])
		if wantName != haveName {
			return false
		}
		for _, part := range append(wantParts, haveParts...) {
			if pkg, _, _ := splitPnpmKey(part); pkg == name {
				return false
			}
		}
		// A snapshot that was already installed is fine by itself, but
		// not as a new way to the bumped package: through it a consumer
		// could reach another version than the one it had, or the target.
		return !reachesBumped(have) && installedBefore(have, map[string]bool{})
	}
	beforeRefs, afterRefs := before.refs(), afterDeps
	for _, parent := range sortedKeys(stringSetOf(beforeRefs)) {
		if parentName, parentVersion, _ := splitPnpmKey(parent); parentName == name {
			// A moved copy's own dependencies are the target release's.
			if parsed, ok := parseVersion(parentVersion); ok && versionListed(moved, parsed) {
				continue
			}
		}
		renamed := rename(parent)
		got, ok := afterRefs[renamed]
		if !ok {
			if strings.HasPrefix(parent, "importer ") {
				return fmt.Errorf("%s is not in the lockfile after the upgrade", parent)
			}
			continue
		}
		deps := beforeRefs[parent]
		for _, dep := range sortedKeys(stringSet(deps)) {
			want, have := rename(deps[dep]), "nothing"
			if ref, ok := got[dep]; ok {
				have = ref
			}
			if pointedAtMoved(deps[dep]) {
				want, have = withoutPeers(want), withoutPeers(have)
			}
			if have != want && !rebound(want, have) {
				return fmt.Errorf("%s resolves %s to %s, not %s", renamed, dep, have, want)
			}
		}
	}
	return nil
}

// pnpmRefParts lists the packages a snapshot reference names, the package
// itself first and then its peers at any depth: "a@1.0.0(b@2.0.0(c@3.0.0))"
// is a@1.0.0, b@2.0.0 and c@3.0.0.
func pnpmRefParts(ref string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(strings.TrimPrefix(ref, "/"), func(r rune) bool { return r == '(' || r == ')' }) {
		if _, _, ok := splitDescriptor(part); !ok {
			return nil
		}
		out = append(out, part)
	}
	return out
}

// pnpmRenamer rewrites a snapshot reference as it reads once the moved
// copies of name are the target: in the key itself and in any peer suffix.
func pnpmRenamer(name string, target version, moved []version) func(string) string {
	if len(moved) == 0 {
		return func(ref string) string { return ref }
	}
	var alternatives []string
	for _, current := range moved {
		alternatives = append(alternatives, regexp.QuoteMeta(current.String()))
	}
	pattern := regexp.MustCompile(`(^|\()` + regexp.QuoteMeta(name) + `@(?:` + strings.Join(alternatives, "|") + `)([()]|$)`)
	replacement := "${1}" + name + "@" + target.String() + "${2}"
	return func(ref string) string {
		for {
			next := pattern.ReplaceAllString(ref, replacement)
			if next == ref {
				return ref
			}
			ref = next
		}
	}
}

// refs lists every dependency in the lockfile by parent, as the full
// snapshot reference it resolves to, such as "a@1.0.0(b@2.0.0)". A parent
// is a package key or "importer <id> <section>".
func (l pnpmLock) refs() map[string]map[string]string {
	out := map[string]map[string]string{}
	add := func(parent, dep, raw string) {
		if out[parent] == nil {
			out[parent] = map[string]string{}
		}
		out[parent][dep] = pnpmFullRef(dep, raw)
	}
	for key, node := range l.nodes {
		// A package without dependencies is listed too: it is still there.
		parent := strings.TrimPrefix(key, "/")
		if out[parent] == nil {
			out[parent] = map[string]string{}
		}
		for _, deps := range []map[string]string{node.Dependencies, node.OptionalDependencies} {
			for dep, raw := range deps {
				add(parent, dep, raw)
			}
		}
	}
	for id, importer := range l.importers {
		for section, deps := range importer.sections() {
			if out["importer "+id+" "+section] == nil {
				out["importer "+id+" "+section] = map[string]string{}
			}
			for dep, entry := range deps {
				add("importer "+id+" "+section, dep, entry.Version)
			}
		}
	}
	return out
}

// pnpmFullRef is the snapshot key a dependency listed as dep resolves to:
// "1.2.3(p@1.0.0)" is "dep@1.2.3(p@1.0.0)", and an alias keeps its own name.
func pnpmFullRef(dep, raw string) string {
	ref := strings.TrimPrefix(strings.TrimPrefix(raw, "npm:"), "/")
	base := ref
	if i := strings.Index(ref, "("); i >= 0 {
		base = ref[:i]
	}
	if !strings.Contains(base, ":") {
		if _, _, ok := splitDescriptor(base); ok {
			return ref
		}
	}
	return dep + "@" + ref
}

func stringSetOf[V any](values map[string]V) map[string]bool {
	set := map[string]bool{}
	for key := range values {
		set[key] = true
	}
	return set
}

// verifyPnpmOverrides checks that pnpm read the pins: the lockfile records
// the overrides it applied.
func verifyPnpmOverrides(after pnpmLock, pins map[string]string) error {
	for _, key := range sortedKeys(stringSet(pins)) {
		if got := after.overrides[key]; got != pins[key] {
			return fmt.Errorf("pnpm did not apply the override %s", key)
		}
	}
	return nil
}
