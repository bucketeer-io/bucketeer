package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
}

type pnpmLockFile struct {
	LockfileVersion string                  `yaml:"lockfileVersion"`
	Overrides       map[string]string       `yaml:"overrides"`
	Importers       map[string]pnpmImporter `yaml:"importers"`
	// A lockfile 6 of a single project lists its dependencies at the top.
	Single    pnpmImporter           `yaml:",inline"`
	Packages  map[string]pnpmPackage `yaml:"packages"`
	Snapshots map[string]pnpmPackage `yaml:"snapshots"`
}

// pnpmLock is a parsed lockfile: the workspace projects (importers) and the
// installed packages, each with the packages it depends on.
type pnpmLock struct {
	version   string
	overrides map[string]string
	importers map[string]pnpmImporter
	// nodes are the installed packages by key, name@version with the peer
	// suffix pnpm adds, such as "a@1.0.0(b@2.0.0)".
	nodes map[string]pnpmPackage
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
	lock := pnpmLock{version: file.LockfileVersion, overrides: file.Overrides, importers: file.Importers, nodes: map[string]pnpmPackage{}}
	switch {
	case strings.HasPrefix(file.LockfileVersion, "9."):
		for key, node := range file.Snapshots {
			lock.nodes[key] = node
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
		}
		if len(lock.importers) == 0 {
			lock.importers = map[string]pnpmImporter{".": file.Single}
		}
	default:
		return pnpmLock{}, fmt.Errorf("unsupported pnpm lockfile version %q", file.LockfileVersion)
	}
	return lock, nil
}

// pnpmKey splits a package key such as "@a/b@1.2.3(c@4.0.0)" into its name
// and version.
func pnpmKey(key string) (string, version, bool) {
	key = strings.TrimPrefix(key, "/")
	if i := strings.Index(key, "("); i >= 0 {
		key = key[:i]
	}
	name, rng, ok := splitDescriptor(key)
	if !ok {
		return "", version{}, false
	}
	parsed, ok := parseVersion(rng)
	return name, parsed, ok
}

// pnpmRef reads the version a dependency named name resolves to. It is
// "1.2.3(peer@1.0.0)" for the package itself, or "other@1.2.3" for an alias.
// A link to a workspace project or a file has no version.
func pnpmRef(name, ref string) (string, version, bool) {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "npm:"), "/")
	if i := strings.Index(ref, "("); i >= 0 {
		ref = ref[:i]
	}
	if parsed, ok := parseVersion(ref); ok {
		return name, parsed, true
	}
	pkg, rng, ok := splitDescriptor(ref)
	if !ok {
		return "", version{}, false
	}
	parsed, ok := parseVersion(rng)
	return pkg, parsed, ok
}

// versions lists every installed version of name, lowest first.
func (l pnpmLock) versions(name string) []version {
	seen := map[version]bool{}
	var out []version
	for key := range l.nodes {
		pkg, parsed, ok := pnpmKey(key)
		if ok && pkg == name && !seen[parsed] {
			seen[parsed] = true
			out = append(out, parsed)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].less(out[j]) })
	return out
}

func (l pnpmLock) hasVersion(name string, want version) bool {
	return versionListed(l.versions(name), want)
}

// pnpmEdge is one dependency on the package: from another package, or from a
// workspace project (importer) and one of its package.json sections.
type pnpmEdge struct {
	// parent is the package key without its peer suffix, or "importer <id>
	// <section>" for a workspace project.
	parent        string
	parentName    string
	parentVersion string
	importer      string
	section       string
	// alias is the name the dependency is listed under, when it differs.
	alias string
	// peers is the peer suffix of the parent's key, such as "(b@2.0.0)".
	peers    string
	resolved version
}

// peerOf tells whether the parent is the variant pnpm installs for name at
// one of versions as its peer. Such a variant follows that copy: it goes away
// with it, and comes back for the copy that replaces it.
func (e pnpmEdge) peerOf(name string, versions ...version) bool {
	for _, current := range versions {
		needle := "(" + name + "@" + current.String()
		if strings.Contains(e.peers, needle+")") || strings.Contains(e.peers, needle+"(") {
			return true
		}
	}
	return false
}

func (l pnpmLock) edges(name string) []pnpmEdge {
	var out []pnpmEdge
	for key, node := range l.nodes {
		parentName, parentVersion, ok := pnpmKey(key)
		if !ok {
			continue
		}
		for _, deps := range []map[string]string{node.Dependencies, node.OptionalDependencies} {
			for dep, ref := range deps {
				pkg, resolved, ok := pnpmRef(dep, ref)
				if !ok || pkg != name {
					continue
				}
				edge := pnpmEdge{parent: parentName + "@" + parentVersion.String(), parentName: parentName, parentVersion: parentVersion.String(), resolved: resolved}
				if i := strings.Index(key, "("); i >= 0 {
					edge.peers = key[i:]
				}
				if dep != name {
					edge.alias = dep
				}
				out = append(out, edge)
			}
		}
	}
	for id, importer := range l.importers {
		for section, deps := range importer.sections() {
			for dep, entry := range deps {
				pkg, resolved, ok := pnpmRef(dep, entry.Version)
				if !ok || pkg != name {
					continue
				}
				edge := pnpmEdge{parent: "importer " + id + " " + section, importer: id, section: section, resolved: resolved}
				if dep != name {
					edge.alias = dep
				}
				out = append(out, edge)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].parent != out[j].parent {
			return out[i].parent < out[j].parent
		}
		return out[i].resolved.less(out[j].resolved)
	})
	return out
}

// devOnly is the yarn rule for pnpm: the installed copy is only in the
// devDependencies of workspace projects, and no package depends on it.
func (l pnpmLock) devOnly(name string, installed version) bool {
	dev := false
	for _, edge := range l.edges(name) {
		if edge.resolved != installed {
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
// packageManager, such as "pnpm@10.5.2+sha512.abc".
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

func rawsFromPnpm(pkg, installedText string, fixes []version, path, vulnID, root string) ([]raw, string) {
	if !npmName.MatchString(pkg) {
		return nil, attentionPrefix + vulnID + ": unexpected npm package " + pkg
	}
	directory := alertDirectory(path)
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(directory), "package.json"))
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
	text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return nil, "skip " + vulnID + ": " + pkg + " is not in " + path
	}
	lock, err := parsePnpmLock(string(text))
	if err != nil {
		return nil, attentionPrefix + vulnID + ": " + err.Error()
	}
	// The fix runs the pnpm the repository pins, so a lockfile it cannot
	// rewrite in its own format is not touched.
	if _, err := pnpmManagerVersion(manifest); err != nil {
		return nil, attentionPrefix + vulnID + ": " + directory + "/" + err.Error()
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
	found := candidates("pnpm", pkg, map[string]version{directory: installed}, fixes, vulnID, false)
	return found, policyNote(pkg, installedText, map[string]version{directory: installed}, fixes, false, len(found) > 0)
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

func planPnpmUpdate(lock pnpmLock, name string, target version, action string) (pnpmPlan, error) {
	moving := movableVersions(lock.versions(name), target, action)
	if len(moving) == 0 {
		return pnpmPlan{}, fmt.Errorf("%s is not behind %s in the lockfile", name, target)
	}
	edges := lock.edges(name)
	direct := map[pnpmDirect]bool{}
	parents := map[string]bool{}
	for _, edge := range edges {
		if !versionListed(moving, edge.resolved) {
			continue
		}
		if edge.alias != "" {
			return pnpmPlan{}, fmt.Errorf("%s is installed under the alias %s", name, edge.alias)
		}
		if edge.importer != "" {
			direct[pnpmDirect{edge.importer, edge.section}] = true
			continue
		}
		// The moving copy is this parent's peer. The package that brings
		// the parent in is pinned instead, and the parent follows it.
		if edge.peerOf(name, moving...) {
			continue
		}
		parents[edge.parentName] = true
	}
	overrides := map[string]string{}
	for _, parent := range sortedKeys(parents) {
		byName := func(edge pnpmEdge) bool { return edge.importer == "" && edge.parentName == parent }
		if pnpmSelectorIsSafe(edges, byName, target, moving) {
			overrides[parent+">"+name] = target.String()
			continue
		}
		// Another version of the parent holds a copy that must stay, so
		// each parent version with a moving copy gets its own key.
		for _, edge := range edges {
			if !byName(edge) || !versionListed(moving, edge.resolved) {
				continue
			}
			parentVersion := edge.parentVersion
			byVersion := func(other pnpmEdge) bool { return byName(other) && other.parentVersion == parentVersion }
			if !pnpmSelectorIsSafe(edges, byVersion, target, moving) {
				return pnpmPlan{}, fmt.Errorf("%s@%s>%s would also change another release line", parent, parentVersion, name)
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

// pnpmSelectorIsSafe tells whether every copy a selector reaches is moving or
// already at the target. An override pins all of them, so it would downgrade
// a newer copy or move another release line.
func pnpmSelectorIsSafe(edges []pnpmEdge, selects func(pnpmEdge) bool, target version, moved []version) bool {
	for _, edge := range edges {
		if selects(edge) && edge.resolved != target && !versionListed(moved, edge.resolved) {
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
// installed, no moved version is left, no other version of the package was
// removed, and every package and project that depended on a moved copy now
// gets the target while the others resolve as before. A parent that is the
// variant for a moved copy as its peer follows that copy and is not compared.
func verifyPnpmEdges(before, after pnpmLock, name string, target version, moved []version) error {
	if !after.hasVersion(name, target) {
		return fmt.Errorf("%s %s is not in the lockfile after the upgrade", name, target)
	}
	for _, current := range moved {
		if current != target && after.hasVersion(name, current) {
			return fmt.Errorf("%s %s is still in the lockfile", name, current)
		}
	}
	for _, current := range before.versions(name) {
		if current != target && !versionListed(moved, current) && !after.hasVersion(name, current) {
			return fmt.Errorf("%s %s was removed from the lockfile", name, current)
		}
	}
	followers := append([]version{target}, moved...)
	resolvedBy := func(lock pnpmLock) map[string]map[version]bool {
		out := map[string]map[version]bool{}
		for _, edge := range lock.edges(name) {
			if edge.importer == "" && edge.peerOf(name, followers...) {
				continue
			}
			if out[edge.parent] == nil {
				out[edge.parent] = map[version]bool{}
			}
			out[edge.parent][edge.resolved] = true
		}
		return out
	}
	afterEdges := resolvedBy(after)
	for parent, versions := range resolvedBy(before) {
		want := map[version]bool{}
		for current := range versions {
			if versionListed(moved, current) {
				current = target
			}
			want[current] = true
		}
		got := afterEdges[parent]
		if len(got) != len(want) {
			return fmt.Errorf("%s resolves %s to %s, not %s", parent, name, versionSetText(got), versionSetText(want))
		}
		for current := range want {
			if !got[current] {
				return fmt.Errorf("%s resolves %s to %s, not %s", parent, name, versionSetText(got), versionSetText(want))
			}
		}
	}
	return nil
}

func versionSetText(set map[version]bool) string {
	if len(set) == 0 {
		return "nothing"
	}
	list := make([]version, 0, len(set))
	for current := range set {
		list = append(list, current)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].less(list[j]) })
	parts := make([]string, len(list))
	for i, current := range list {
		parts[i] = current.String()
	}
	return strings.Join(parts, ", ")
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

// overridesInWorkspace says where the pins go. pnpm reads overrides from
// pnpm-workspace.yaml from 10.5, but not while package.json has a pnpm
// field, so the file that already takes effect is used.
func overridesInWorkspace(manifest map[string]any, hasWorkspace bool, pnpm version) bool {
	if !hasWorkspace || pnpm.less(pnpmWorkspaceOverrides) {
		return false
	}
	_, inManifest := manifest["pnpm"]
	return !inManifest
}

// workspaceOverrides reads the overrides of pnpm-workspace.yaml.
func workspaceOverrides(text string) (map[string]string, error) {
	var file struct {
		Overrides map[string]string `yaml:"overrides"`
	}
	if err := yaml.Unmarshal([]byte(text), &file); err != nil {
		return nil, fmt.Errorf("pnpm-workspace.yaml cannot be read")
	}
	return file.Overrides, nil
}

// upsertWorkspaceOverrides writes the overrides block of pnpm-workspace.yaml
// and leaves every other line as it was.
func upsertWorkspaceOverrides(text string, values map[string]string) (string, error) {
	block, err := overridesBlock(values)
	if err != nil {
		return "", err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", fmt.Errorf("pnpm-workspace.yaml cannot be read")
	}
	if strings.TrimSpace(text) == "" || len(doc.Content) == 0 {
		return block, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return "", fmt.Errorf("pnpm-workspace.yaml is not a mapping")
	}
	lines := strings.SplitAfter(text, "\n")
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "overrides" {
			continue
		}
		start := root.Content[i].Line - 1
		end := len(lines)
		if i+2 < len(root.Content) {
			end = root.Content[i+2].Line - 1
		}
		// Blank lines and comments before the next key stay with it.
		for end > start+1 {
			trimmed := strings.TrimSpace(lines[end-1])
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				break
			}
			end--
		}
		return strings.Join(lines[:start], "") + block + strings.Join(lines[end:], ""), nil
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + block, nil
}

func overridesBlock(values map[string]string) (string, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, key := range sortedKeys(stringSet(values)) {
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: values[key]})
	}
	doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "overrides"}, mapping,
	}}
	var buf strings.Builder
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// manifestOverrides reads pnpm.overrides of package.json.
func manifestOverrides(manifest map[string]any) map[string]string {
	settings, _ := manifest["pnpm"].(map[string]any)
	raw, _ := settings["overrides"].(map[string]any)
	out := map[string]string{}
	for key, value := range raw {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

// upsertManifestOverrides writes pnpm.overrides into package.json and leaves
// the rest of the text as it was.
func upsertManifestOverrides(text string, values map[string]string) (string, error) {
	open := strings.Index(text, "{")
	if open < 0 {
		return "", fmt.Errorf("package.json is not an object")
	}
	start, end, ok, err := memberSpan(text, open, "pnpm")
	if err != nil {
		return "", err
	}
	if !ok {
		return appendMember(text, open, "pnpm", "{\n    \"overrides\": "+marshalObject(values, "    ")+"\n  }")
	}
	if text[start] != '{' {
		return "", fmt.Errorf("package.json pnpm is not an object")
	}
	oStart, oEnd, ok, err := memberSpan(text, start, "overrides")
	if err != nil {
		return "", err
	}
	if ok {
		if text[oStart] != '{' {
			return "", fmt.Errorf("package.json pnpm.overrides is not an object")
		}
		return text[:oStart] + marshalObject(values, "    ") + text[oEnd:], nil
	}
	comma := ","
	if strings.TrimSpace(text[start+1:end-1]) == "" {
		comma = ""
	}
	return text[:start+1] + "\n    \"overrides\": " + marshalObject(values, "    ") + comma + text[start+1:], nil
}

// setDependencySpec writes one spec in a package.json section and leaves the
// rest of the text as it was. pnpm update would also sort the keys.
func setDependencySpec(text, section, name, spec string) (string, error) {
	open := strings.Index(text, "{")
	if open < 0 {
		return "", fmt.Errorf("package.json is not an object")
	}
	start, _, ok, err := memberSpan(text, open, section)
	if err != nil || !ok || text[start] != '{' {
		return "", fmt.Errorf("package.json has no %s object", section)
	}
	vStart, vEnd, ok, err := memberSpan(text, start, name)
	if err != nil || !ok || text[vStart] != '"' {
		return "", fmt.Errorf("package.json %s has no spec for %s", section, name)
	}
	return text[:vStart] + jsonText(spec) + text[vEnd:], nil
}

// memberSpan finds the value of key directly inside the JSON object that
// opens at open, and returns where it starts and ends.
func memberSpan(text string, open int, key string) (int, int, bool, error) {
	depth := 0
	for j := open; j < len(text); j++ {
		switch text[j] {
		case '"':
			end, err := stringEnd(text, j)
			if err != nil {
				return 0, 0, false, err
			}
			if depth == 1 {
				rest := strings.TrimLeft(text[end:], " \t\r\n")
				var member string
				if strings.HasPrefix(rest, ":") && json.Unmarshal([]byte(text[j:end]), &member) == nil && member == key {
					valueAt := len(text) - len(strings.TrimLeft(rest[1:], " \t\r\n"))
					valueEnd, err := valueEnd(text, valueAt)
					return valueAt, valueEnd, err == nil, err
				}
			}
			j = end - 1
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return 0, 0, false, nil
			}
		}
	}
	return 0, 0, false, fmt.Errorf("package.json is not closed")
}

func stringEnd(text string, start int) (int, error) {
	for j := start + 1; j < len(text); j++ {
		switch text[j] {
		case '\\':
			j++
		case '"':
			return j + 1, nil
		}
	}
	return 0, fmt.Errorf("package.json has an unclosed string")
}

func valueEnd(text string, start int) (int, error) {
	if start >= len(text) {
		return 0, fmt.Errorf("package.json ends early")
	}
	switch text[start] {
	case '"':
		return stringEnd(text, start)
	case '{', '[':
		depth := 0
		for j := start; j < len(text); j++ {
			switch text[j] {
			case '"':
				end, err := stringEnd(text, j)
				if err != nil {
					return 0, err
				}
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1, nil
				}
			}
		}
		return 0, fmt.Errorf("package.json is not closed")
	default:
		j := start
		for j < len(text) && !strings.ContainsRune(",}] \t\r\n", rune(text[j])) {
			j++
		}
		return j, nil
	}
}

// appendMember adds a member at the end of the object that opens at open.
func appendMember(text string, open int, key, encoded string) (string, error) {
	end, err := valueEnd(text, open)
	if err != nil {
		return "", err
	}
	closeBrace := end - 1
	prefix := strings.TrimRight(text[:closeBrace], " \t\r\n")
	comma := ","
	if strings.HasSuffix(prefix, "{") || strings.HasSuffix(prefix, ",") {
		comma = ""
	}
	return prefix + comma + "\n  " + jsonText(key) + ": " + encoded + "\n" + text[closeBrace:], nil
}

// marshalObject writes a sorted string object whose closing brace is at
// indent, one member per line.
func marshalObject(values map[string]string, indent string) string {
	keys := sortedKeys(stringSet(values))
	var buf strings.Builder
	buf.WriteString("{\n")
	for i, key := range keys {
		buf.WriteString(indent + "  " + jsonText(key) + ": " + jsonText(values[key]))
		if i < len(keys)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString(indent + "}")
	return buf.String()
}

// jsonText encodes a JSON string as pnpm writes it: ">" in an override key
// stays as it is, not \u003e.
func jsonText(value string) string {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(buf.String(), "\n")
}

// importerDir is the directory of a workspace project, refusing an id that
// leaves the repository.
func importerDir(cwd, importer string) (string, error) {
	if importer == "." {
		return cwd, nil
	}
	if !filepath.IsLocal(filepath.FromSlash(importer)) {
		return "", fmt.Errorf("unexpected workspace project %q", importer)
	}
	return filepath.Join(cwd, filepath.FromSlash(importer)), nil
}

func checkPnpmVersion(cwd string, env []string, want version) error {
	cmd := exec.Command("pnpm", "--version")
	cmd.Dir = cwd
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("pnpm --version: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != want.String() {
		return fmt.Errorf("pnpm %s is installed, but package.json asks for %s", got, want)
	}
	return nil
}

func applyPnpm(root string, item bump) error {
	// pnpm runs dependency lifecycle scripts. They get the same environment
	// as yarn's, without the tokens, and --ignore-scripts keeps them from
	// running at all.
	env := dependencyEnv()
	for _, directory := range item.directories {
		cwd := modulePathJoin(root, directory)
		lockPath := filepath.Join(cwd, pnpmLockName)
		manifestPath := filepath.Join(cwd, "package.json")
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
		if err := checkPnpmVersion(cwd, env, pnpmVersion); err != nil {
			return err
		}
		before, err := parsePnpmLock(string(lockText))
		if err != nil {
			return err
		}
		plan, err := planPnpmUpdate(before, item.name, item.target, item.action)
		if err != nil {
			return err
		}
		for _, direct := range plan.direct {
			if err := pnpmUpdateDirect(cwd, env, direct, item.name, item.target); err != nil {
				return err
			}
		}
		var pins map[string]string
		if len(plan.overrides) > 0 {
			pins, err = writePnpmOverrides(cwd, pnpmVersion, item.name, item.target, plan)
			if err != nil {
				return err
			}
		}
		// CI makes a frozen install the default, so the first install asks
		// for the lockfile to be written. The second proves it is consistent.
		if err := run(cwd, env, "pnpm", "install", "--no-frozen-lockfile", "--ignore-scripts"); err != nil {
			return err
		}
		if err := run(cwd, env, "pnpm", "install", "--frozen-lockfile", "--ignore-scripts"); err != nil {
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
func pnpmUpdateDirect(cwd string, env []string, direct pnpmDirect, name string, target version) error {
	dir, err := importerDir(cwd, direct.importer)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(dir, "package.json")
	original, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	if err := run(dir, env, "pnpm", "update", name+"@"+target.String(), "--ignore-scripts"); err != nil {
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

// writePnpmOverrides merges the pins into the overrides pnpm reads, and
// returns every override that file now sets.
func writePnpmOverrides(cwd string, pnpmVersion version, name string, target version, plan pnpmPlan) (map[string]string, error) {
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
	if overridesInWorkspace(manifest, workspaceErr == nil, pnpmVersion) {
		existing, err := workspaceOverrides(string(workspaceText))
		if err != nil {
			return nil, err
		}
		merged, err := mergePnpmOverrides(existing, plan.overrides, name, target, plan.moved)
		if err != nil {
			return nil, err
		}
		updated, err := upsertWorkspaceOverrides(string(workspaceText), merged)
		if err != nil {
			return nil, err
		}
		return merged, os.WriteFile(workspacePath, []byte(updated), 0o644)
	}
	merged, err := mergePnpmOverrides(manifestOverrides(manifest), plan.overrides, name, target, plan.moved)
	if err != nil {
		return nil, err
	}
	updated, err := upsertManifestOverrides(string(manifestText), merged)
	if err != nil {
		return nil, err
	}
	return merged, os.WriteFile(manifestPath, []byte(updated), 0o644)
}
