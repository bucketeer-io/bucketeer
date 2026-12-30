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
)

var (
	goLineRE      = regexp.MustCompile(`(?m)^go (\d+\.\d+\.\d+)$`)
	toolchainRE   = regexp.MustCompile(`(?m)^toolchain go(\d+\.\d+\.\d+)$`)
	goImageRE     = regexp.MustCompile(`(golang:|go)(\d+\.\d+\.\d+)`)
	tagRE         = regexp.MustCompile(`(?m)^TAG=v(\d+)\.(\d+)\.(\d+)$`)
	yarnVersionRE = regexp.MustCompile(`^  version "([^"]+)"$`)
)

func sameLineBehind(current version, ok bool, target version) bool {
	return ok && current.less(target) && current.major == target.major && current.minor == target.minor
}

func updateGoMod(text string, target version) string {
	text = goLineRE.ReplaceAllStringFunc(text, func(line string) string {
		match := goLineRE.FindStringSubmatch(line)
		current, ok := parseVersion(match[1])
		if !sameLineBehind(current, ok, target) {
			return line
		}
		return "go " + target.String()
	})
	return toolchainRE.ReplaceAllStringFunc(text, func(line string) string {
		match := toolchainRE.FindStringSubmatch(line)
		current, ok := parseVersion(match[1])
		if !sameLineBehind(current, ok, target) {
			return line
		}
		return "toolchain go" + target.String()
	})
}

func updateGoImages(text string, target version) string {
	return goImageRE.ReplaceAllStringFunc(text, func(token string) string {
		match := goImageRE.FindStringSubmatch(token)
		current, ok := parseVersion(match[2])
		if !sameLineBehind(current, ok, target) {
			return token
		}
		return match[1] + target.String()
	})
}

// nextImageTag writes the next helper-image tag. Every pull request in a run
// starts from the same main, so adding one to the tag in that file gives two
// pull requests the same tag and the second image is not published. floor is
// the highest tag already reserved for this image; the result is one past
// both the file and that reservation.
func nextImageTag(text string, floor version) string {
	return tagRE.ReplaceAllStringFunc(text, func(line string) string {
		match := tagRE.FindStringSubmatch(line)
		major, _ := strconv.Atoi(match[1])
		minor, _ := strconv.Atoi(match[2])
		patch, _ := strconv.Atoi(match[3])
		next := version{major, minor, patch + 1}
		if !floor.less(next) {
			next = version{floor.major, floor.minor, floor.patch + 1}
		}
		return "TAG=v" + next.String()
	})
}

func incrementTag(text string) string {
	return nextImageTag(text, version{})
}

// imageLine is written on a pull request that reserves a helper image TAG.
// The next run reads it and will not publish that same tag.
var imageLine = regexp.MustCompile(`(?m)^Image: ([A-Za-z0-9._/-]+)(?: v(\d+\.\d+\.\d+))?$`)

func imagesHeld(prs []pullRequest) (map[string]bool, map[string]version) {
	held := map[string]bool{}
	floors := map[string]version{}
	for _, pr := range prs {
		for _, match := range imageLine.FindAllStringSubmatch(pr.Body, -1) {
			held[match[1]] = true
			if match[2] == "" {
				continue
			}
			parsed, ok := parseVersion(match[2])
			if !ok || !floors[match[1]].less(parsed) {
				continue
			}
			floors[match[1]] = parsed
		}
	}
	return held, floors
}

// releaseImageTags drops a bump whose image tag is already moved by an open
// pull request, and records the images each remaining bump would move. A tag
// is claimed for this run only after that pull request exists, so a bump that
// is rejected does not block the next fix for the same image.
func releaseImageTags(root string, bumps []bump, prs []pullRequest) ([]bump, []string) {
	held, _ := imagesHeld(prs)
	var ready []bump
	var notes []string
	for _, item := range withImages(root, bumps) {
		if conflict := imageConflict(item, held); conflict != "" {
			notes = append(notes, fmt.Sprintf("skip %s %s: the %s image tag already has an open bump", item.name, item.target, conflict))
			continue
		}
		ready = append(ready, item)
	}
	return ready, notes
}

// withImages fills in the helper images each bump retags.
func withImages(root string, bumps []bump) []bump {
	for i := range bumps {
		bumps[i].images = taggedImages(root, bumps[i])
	}
	return bumps
}

// reservedConflict returns an image of item that reservedFor keeps for
// another fix, by its key: the image tags of fixes that stay open until
// their replacement opens.
func reservedConflict(item bump, reservedFor map[string]string) string {
	for _, image := range item.images {
		if key, ok := reservedFor[image]; ok && key != item.key() {
			return image
		}
	}
	return ""
}

func imageConflict(item bump, claimed map[string]bool) string {
	for _, image := range item.images {
		if claimed[image] {
			return image
		}
	}
	return ""
}

func claimImages(claimed map[string]bool, images []string) {
	for _, image := range images {
		claimed[image] = true
	}
}

// takeImagePlan is the dry-run view: it assumes every bump opens, so only the
// first bump for an image is shown. The apply loop claims a tag only after
// the pull request exists and then tries the bump that was waiting.
// reservedFor is passed to reservedConflict.
func takeImagePlan(bumps []bump, max int, reservedFor map[string]string) ([]bump, []string) {
	claimed := map[string]bool{}
	var ready []bump
	var notes []string
	for _, item := range bumps {
		if len(ready) >= max {
			notes = append(notes, fmt.Sprintf("skip %s %s: the run limit is %d", item.name, item.target, max))
			continue
		}
		conflict := imageConflict(item, claimed)
		if conflict == "" {
			conflict = reservedConflict(item, reservedFor)
		}
		if conflict != "" {
			notes = append(notes, fmt.Sprintf("skip %s %s: the %s image tag already has an open bump", item.name, item.target, conflict))
			continue
		}
		claimImages(claimed, item.images)
		ready = append(ready, item)
	}
	return ready, notes
}

func taggedImages(root string, item bump) []string {
	switch item.ecosystem {
	case "go":
		var out []string
		for _, directory := range item.directories {
			if makefileHasTag(modulePathJoin(root, directory)) {
				out = append(out, directory)
			}
		}
		sort.Strings(out)
		return out
	case "stdlib":
		return stdlibTaggedImages(root, item.target)
	default:
		return nil
	}
}

func makefileHasTag(dir string) bool {
	text, err := os.ReadFile(filepath.Join(dir, "Makefile"))
	if err != nil {
		return false
	}
	return tagRE.MatchString(string(text))
}

func stdlibTaggedImages(root string, target version) []string {
	seen := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "Dockerfile" {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || skippedPath(rel) {
			return nil
		}
		text, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		if updateGoImages(string(text), target) == string(text) {
			return nil
		}
		if makefileHasTag(filepath.Dir(path)) {
			seen[moduleDir(rel)] = true
		}
		return nil
	})
	devcontainer := filepath.Join(root, ".github", ".devcontainer", "Dockerfile")
	if text, err := os.ReadFile(devcontainer); err == nil && updateGoImages(string(text), target) != string(text) {
		if makefileHasTag(filepath.Dir(devcontainer)) {
			seen[".github/.devcontainer"] = true
		}
	}
	return sortedKeys(seen)
}

func readGoMods(root string) map[string]map[string]version {
	found := map[string]map[string]version{}
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "go.mod" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		for _, part := range parts {
			if part == "vendor" || part == "node_modules" {
				return nil
			}
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		directory := "."
		if dir := filepath.Dir(rel); dir != "." {
			directory = filepath.ToSlash(dir)
		}
		if match := regexp.MustCompile(`(?m)^go (\S+)`).FindStringSubmatch(string(text)); match != nil {
			if parsed, ok := parseVersion(match[1]); ok {
				setVersion(found, "stdlib", directory, parsed)
			}
		}
		for _, line := range strings.Split(string(text), "\n") {
			stripped := strings.TrimSpace(line)
			stripped = strings.TrimPrefix(stripped, "require ")
			fields := strings.Fields(stripped)
			if len(fields) < 2 || !strings.HasPrefix(fields[1], "v") {
				continue
			}
			parsed, ok := parseVersion(fields[1])
			if !ok {
				continue
			}
			setVersion(found, fields[0], directory, parsed)
		}
		return nil
	})
	return found
}

func setVersion(found map[string]map[string]version, module, directory string, parsed version) {
	if found[module] == nil {
		found[module] = map[string]version{}
	}
	found[module][directory] = parsed
}

func yarnVersions(text, name string) []version {
	lines := strings.Split(text, "\n")
	headers := []string{name + "@", `"` + name + "@"}
	var found []version
	for i, line := range lines {
		matched := false
		for _, header := range headers {
			if strings.HasPrefix(line, header) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, follow := range lines[i+1:] {
			if !strings.HasPrefix(follow, " ") {
				break
			}
			match := yarnVersionRE.FindStringSubmatch(follow)
			if match == nil {
				continue
			}
			if parsed, ok := parseVersion(match[1]); ok {
				found = append(found, parsed)
			}
			break
		}
	}
	return found
}

func directDevOnly(manifest map[string]any, name string) bool {
	deps, _ := manifest["dependencies"].(map[string]any)
	optional, _ := manifest["optionalDependencies"].(map[string]any)
	dev, _ := manifest["devDependencies"].(map[string]any)
	_, inDeps := deps[name]
	_, inOptional := optional[name]
	_, inDev := dev[name]
	return inDev && !inDeps && !inOptional
}

// directSections are the manifest sections yarn upgrade can move. A package in
// any of them is changed through its own spec, not through a resolution.
var directSections = []string{"dependencies", "optionalDependencies", "devDependencies"}

// alertDirectory is the module or package directory an alert was raised on.
func alertDirectory(path string) string {
	return filepath.ToSlash(filepath.Dir(path))
}

// inDirectory keeps only the copy in the directory the alert named. Another
// go.mod with the same module was scanned on its own, and govulncheck may
// have found the vulnerable function is not called there.
func inDirectory(installed map[string]version, directory string) map[string]version {
	current, ok := installed[directory]
	if !ok {
		return nil
	}
	return map[string]version{directory: current}
}

func parseFixedList(text string) []version {
	var found []version
	for _, part := range strings.Split(text, ",") {
		if parsed, ok := parseVersion(part); ok {
			found = append(found, parsed)
		}
	}
	return found
}

func parseTrivy(message string) (string, string, string, bool) {
	fields := map[string]string{}
	for _, line := range strings.Split(message, "\n") {
		key, value, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	pkg, installed, fixed := fields["Package"], fields["Installed Version"], fields["Fixed Version"]
	if pkg == "" || installed == "" || fixed == "" {
		return "", "", "", false
	}
	return pkg, installed, fixed, true
}

func rawsFromTrivy(message, path, vulnID string, versions map[string]map[string]version, root string, ignored map[string]bool) ([]raw, string) {
	if ignored[vulnID] {
		return nil, "skip " + vulnID + ": accepted exception"
	}
	pkg, installedText, fixedText, ok := parseTrivy(message)
	if !ok {
		return nil, attentionPrefix + vulnID + ": the alert has no package or fixed version"
	}
	fixes := parseFixedList(fixedText)
	if len(fixes) == 0 {
		return nil, attentionPrefix + vulnID + ": fixed version " + fixedText + " is not a release"
	}
	if strings.HasSuffix(path, "go.mod") {
		name := pkg
		if pkg == "stdlib" || pkg == "std" {
			name = "stdlib"
		}
		if heldModule(name) {
			return nil, "skip " + name + ": held until HashiCorp signing credentials are rotated"
		}
		if name != "stdlib" && !modulePath.MatchString(name) {
			return nil, attentionPrefix + vulnID + ": unexpected module path " + name
		}
		ecosystem, installed, toolchain := "go", inDirectory(versions[name], alertDirectory(path)), false
		if name == "stdlib" {
			// One Go version is shared by every module and Dockerfile.
			ecosystem, installed, toolchain = "stdlib", versions[name], true
		}
		// Trivy found the package in this go.mod, so a missing version is one
		// readGoMods could not parse, such as a pseudo-version or "go 1.26".
		if _, ok := versions[name][alertDirectory(path)]; !ok {
			return nil, attentionPrefix + name + " " + installedText + ": " + reasonNoRelease
		}
		found := candidates(ecosystem, name, installed, fixes, vulnID, toolchain)
		return found, policyNote(name, installedText, installed, fixes, toolchain, len(found) > 0)
	}
	if strings.HasSuffix(path, "yarn.lock") {
		if !npmName.MatchString(pkg) {
			return nil, attentionPrefix + vulnID + ": unexpected npm package " + pkg
		}
		directory := filepath.ToSlash(filepath.Dir(path))
		manifestPath := filepath.Join(root, filepath.FromSlash(directory), "package.json")
		data, err := os.ReadFile(manifestPath)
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
		lock, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return nil, "skip " + vulnID + ": " + pkg + " is not in " + path
		}
		// The fix is applied with yarn 1 commands, which would rewrite a
		// lockfile from yarn 2 or later in the old format.
		if berryLock(string(lock)) {
			return nil, attentionPrefix + vulnID + ": " + path + " is from yarn 2 or later, which the bot does not update"
		}
		if !lockHasVersion(string(lock), pkg, installed) {
			return nil, "skip " + vulnID + ": installed version " + installed.String() + " is not in " + path
		}
		// Trivy leaves out development-only packages. A dev dependency it
		// still reports is also pulled in by a runtime package, and that copy
		// needs the fix. Only a copy nothing else depends on is dev tooling.
		if directDevOnly(manifest, pkg) && len(yarnParents(string(lock), pkg, installed)) == 0 {
			return nil, "skip " + vulnID + ": " + pkg + " is a dev dependency"
		}
		found := candidates("yarn", pkg, map[string]version{directory: installed}, fixes, vulnID, false)
		// The plan only reads the lockfile and package.json, so a fix it
		// refuses is reported now, not left to fail in every run.
		for _, item := range found {
			if _, _, _, err := planYarnUpdate(string(lock), manifest, pkg, item.target, item.action); err != nil {
				return nil, attentionPrefix + pkg + " " + installedText + ": the bot cannot update it: " + err.Error()
			}
		}
		return found, policyNote(pkg, installedText, map[string]version{directory: installed}, fixes, false, len(found) > 0)
	}
	if filepath.Base(path) == pnpmLockName {
		return rawsFromPnpm(pkg, installedText, fixes, path, vulnID, root)
	}
	return nil, attentionPrefix + vulnID + ": the bot only updates go.mod, yarn 1 and pnpm lockfiles, not " + path
}

type osvAdvisory struct {
	Aliases  []string `json:"aliases"`
	Affected []struct {
		Package struct {
			Name string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
}

func fixedVersions(advisory osvAdvisory, module string) []version {
	var found []version
	for _, entry := range advisory.Affected {
		if entry.Package.Name != module {
			continue
		}
		for _, block := range entry.Ranges {
			for _, event := range block.Events {
				if fixed, ok := event["fixed"]; ok {
					if parsed, ok := parseVersion(fixed); ok {
						found = append(found, parsed)
					}
				}
			}
		}
	}
	return found
}

func govulncheckReachable(message string) bool {
	// govulncheck sets the SARIF result level to "error" only when this
	// sentence is the finding: the vulnerable function is on a call stack.
	// Imported and module-level findings use a different sentence. Match the
	// sentence, the same reachability gate as result.level == "error" in the
	// daily scan. The alerts API does not return that result level on its own.
	return strings.Contains(message, "calls vulnerable functions")
}

func rawsFromGovulncheck(message, path, vulnID string, advisory osvAdvisory, versions map[string]map[string]version, ignored map[string]bool) ([]raw, string) {
	if !govulncheckReachable(message) {
		return nil, "skip " + vulnID + ": the vulnerable function is not called"
	}
	if !strings.HasSuffix(path, "go.mod") {
		return nil, attentionPrefix + vulnID + ": the alert is not on a go.mod"
	}
	if ignored[vulnID] {
		return nil, "skip " + vulnID + ": accepted exception"
	}
	for _, alias := range advisory.Aliases {
		if ignored[alias] {
			return nil, "skip " + vulnID + ": accepted exception"
		}
	}
	modules := map[string]bool{}
	for _, entry := range advisory.Affected {
		if entry.Package.Name != "" {
			modules[entry.Package.Name] = true
		}
	}
	imports := calledPackages(message)
	if len(imports) == 0 {
		return nil, attentionPrefix + vulnID + ": the alert does not name the vulnerable package"
	}
	chosen := map[string]bool{}
	for _, pkg := range imports {
		if module := moduleForImport(pkg, modules); module != "" {
			chosen[module] = true
		}
	}
	if len(chosen) == 0 {
		return nil, attentionPrefix + vulnID + ": no affected module matches the called package"
	}
	var raws []raw
	var notes, reasons []string
	for _, module := range sortedKeys(chosen) {
		if heldModule(module) {
			notes = append(notes, "skip "+module+": held until HashiCorp signing credentials are rotated")
			continue
		}
		ecosystem := "go"
		installed := inDirectory(versions[module], alertDirectory(path))
		if module == "stdlib" {
			ecosystem = "stdlib"
			installed = versions[module]
		}
		fixes := fixedVersions(advisory, module)
		// govulncheck saw the module called from this go.mod, so a missing
		// version is one readGoMods could not parse, such as a pseudo-version.
		if _, ok := versions[module][alertDirectory(path)]; !ok {
			reasons = append(reasons, module+": "+reasonNoRelease)
			continue
		}
		found := candidates(ecosystem, module, installed, fixes, vulnID, module == "stdlib")
		if reason, directories := blockedDirectories(installed, fixes, module == "stdlib"); reason != "" {
			if len(found) > 0 {
				reason = inDirectories(reason, directories)
			}
			reasons = append(reasons, module+": "+reason)
		} else if len(found) == 0 {
			notes = append(notes, "skip "+module+" for "+vulnID+": already fixed")
		}
		raws = append(raws, found...)
	}
	// A module that needs a person is reported even when another module of
	// the same advisory gets a fix.
	if len(reasons) > 0 {
		return raws, attentionPrefix + vulnID + ": " + strings.Join(reasons, "; ")
	}
	return raws, strings.Join(append(notes, reasons...), "; ")
}

// policyNote reports an installed version a person has to bump, even next to
// fixes the bot opens. Without one, it explains a finding with no fix: the
// installed version is already fixed.
func policyNote(name, installedText string, installed map[string]version, fixes []version, toolchain, opened bool) string {
	if reason, directories := blockedDirectories(installed, fixes, toolchain); reason != "" {
		if opened {
			reason = inDirectories(reason, directories)
		}
		return attentionPrefix + name + " " + installedText + ": " + reason
	}
	if opened {
		return ""
	}
	return "skip " + name + " " + installedText + ": already at the fixed version"
}

func berryLock(lock string) bool {
	for _, line := range strings.Split(lock, "\n") {
		if strings.TrimRight(line, "\r") == "__metadata:" {
			return true
		}
	}
	return false
}

func lockHasVersion(lock, name string, installed version) bool {
	for _, current := range yarnVersions(lock, name) {
		if current == installed {
			return true
		}
	}
	return false
}

type yarnStanza struct {
	descriptors []string
	version     version
	versionOK   bool
	deps        map[string]string
}

func yarnStanzas(text string) []yarnStanza {
	var stanzas []yarnStanza
	var header string
	var lines []string
	flush := func() {
		if header == "" {
			return
		}
		stanzas = append(stanzas, parseYarnStanza(header, lines))
		header, lines = "", nil
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			if header != "" {
				flush()
			}
			continue
		}
		if !strings.HasPrefix(line, " ") {
			if header != "" {
				flush()
			}
			header = strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}
		lines = append(lines, line)
	}
	flush()
	return stanzas
}

func parseYarnStanza(header string, lines []string) yarnStanza {
	stanza := yarnStanza{deps: map[string]string{}}
	for _, part := range strings.Split(header, ", ") {
		part = strings.Trim(strings.TrimSpace(part), `"`)
		if part != "" {
			stanza.descriptors = append(stanza.descriptors, part)
		}
	}
	inDeps := false
	for _, line := range lines {
		if strings.HasPrefix(line, "  dependencies:") {
			inDeps = true
			continue
		}
		if inDeps {
			if !strings.HasPrefix(line, "    ") {
				inDeps = false
				continue
			}
			dep, rng, ok := strings.Cut(strings.TrimSpace(line), " ")
			if ok {
				stanza.deps[strings.Trim(dep, `"`)] = strings.Trim(rng, `"`)
			}
			continue
		}
		match := yarnVersionRE.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		if parsed, ok := parseVersion(match[1]); ok {
			stanza.version = parsed
			stanza.versionOK = true
		}
	}
	return stanza
}

func splitDescriptor(descriptor string) (string, string, bool) {
	at := strings.LastIndex(descriptor, "@")
	if at <= 0 {
		return "", "", false
	}
	return descriptor[:at], descriptor[at+1:], true
}

func yarnParents(text, name string, installed version) []string {
	stanzas := yarnStanzas(text)
	ranges := map[string]bool{}
	for _, stanza := range stanzas {
		if !stanza.versionOK || stanza.version != installed {
			continue
		}
		for _, descriptor := range stanza.descriptors {
			pkg, rng, ok := splitDescriptor(descriptor)
			if ok && pkg == name {
				ranges[rng] = true
			}
		}
	}
	parents := map[string]bool{}
	for _, stanza := range stanzas {
		rng, ok := stanza.deps[name]
		if !ok || !ranges[rng] {
			continue
		}
		for _, descriptor := range stanza.descriptors {
			pkg, _, ok := splitDescriptor(descriptor)
			if ok {
				parents[pkg] = true
			}
		}
	}
	return sortedKeys(parents)
}

func directMatches(manifest map[string]any, lockText, name string, installed version) bool {
	specs := map[string]bool{}
	for _, section := range directSections {
		deps, _ := manifest[section].(map[string]any)
		if spec, ok := deps[name].(string); ok {
			specs[spec] = true
		}
	}
	if len(specs) == 0 {
		return false
	}
	for _, stanza := range yarnStanzas(lockText) {
		if !stanza.versionOK || stanza.version != installed {
			continue
		}
		for _, descriptor := range stanza.descriptors {
			pkg, rng, ok := splitDescriptor(descriptor)
			if ok && pkg == name && specs[rng] {
				return true
			}
		}
	}
	return false
}

func versionsToMove(lock, name string, target version, action string) []version {
	return movableVersions(yarnVersions(lock, name), target, action)
}

func planYarnUpdate(lockText string, manifest map[string]any, name string, target version, action string) (bool, map[string]string, []version, error) {
	moving := versionsToMove(lockText, name, target, action)
	if len(moving) == 0 {
		return false, nil, nil, fmt.Errorf("%s is not behind %s in the lockfile", name, target)
	}
	direct := false
	resolutions := map[string]string{}
	for _, installed := range moving {
		if directMatches(manifest, lockText, name, installed) {
			direct = true
		}
		for _, parent := range yarnParents(lockText, name, installed) {
			// Yarn matches a resolution against the full path from the root,
			// so a direct parent/name misses clipboardy/execa/name. The same
			// parent name can also select another release line. Refuse that
			// selector instead of moving the line that was excluded.
			if !selectorIsSafe(lockText, parent, name, target, moving) {
				return false, nil, nil, fmt.Errorf("%s/%s would also change another release line", parent, name)
			}
			resolutions["**/"+parent+"/"+name] = target.String()
		}
	}
	if !direct && len(resolutions) == 0 {
		return false, nil, nil, fmt.Errorf("no dependency selects %s %s", name, target)
	}
	return direct, resolutions, moving, nil
}

func resolutionSelectsAll(key, name string) bool {
	return key == name || key == "**/"+name
}

func versionListed(list []version, want version) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// mergeResolutionPins folds parent-specific pins into the manifest. Yarn 1
// uses the first matching resolution, and a broad "package" entry is visited
// before "**/parent/package" when the broad key sorts first. A broad entry is
// moved to the target when every locked copy can move. Otherwise it is
// replaced with one pin per parent, so a copy that must stay does not float
// and does not hide the fix.
func mergeResolutionPins(existing, extra map[string]string, lock, name string, target version, moved []version) map[string]string {
	result := map[string]string{}
	for key, value := range existing {
		result[key] = value
	}
	var broad []string
	for key := range result {
		if resolutionSelectsAll(key, name) && !resolutionPastTarget(result[key], lock, name, target) {
			broad = append(broad, key)
		}
	}
	if len(broad) > 0 {
		othersStay := false
		seen := map[version]bool{}
		for _, current := range yarnVersions(lock, name) {
			if seen[current] || !current.less(target) {
				seen[current] = true
				continue
			}
			seen[current] = true
			if !versionListed(moved, current) {
				othersStay = true
			}
		}
		if !othersStay {
			for _, key := range broad {
				result[key] = target.String()
			}
		} else {
			for _, key := range broad {
				delete(result, key)
			}
			for current := range seen {
				if !current.less(target) {
					continue
				}
				dest := current.String()
				if versionListed(moved, current) {
					dest = target.String()
				}
				for _, parent := range yarnParents(lock, name, current) {
					result["**/"+parent+"/"+name] = dest
				}
			}
		}
	}
	for key, value := range result {
		if resolutionHoldsMoved(key, value, lock, name, moved) {
			result[key] = target.String()
		}
	}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

// resolutionPastTarget tells whether a resolution value is already at the
// target or a later release, which a fix must not lower.
func resolutionPastTarget(value, lock, name string, target version) bool {
	if pinned, ok := parseVersion(value); ok {
		return !pinned.less(target)
	}
	spec := map[string]any{directSections[0]: map[string]any{name: value}}
	for _, installed := range yarnVersions(lock, name) {
		if !installed.less(target) && directMatches(spec, lock, name, installed) {
			return true
		}
	}
	return false
}

// resolutionHoldsMoved tells whether a resolution pins name to a copy that is
// moving. Yarn 1 keeps the lockfile entry a resolution names even when its
// parent no longer depends on the package, so a leftover pin such as
// "**/selfsigned/node-forge" keeps the old copy too.
func resolutionHoldsMoved(key, value, lock, name string, moved []version) bool {
	if !resolutionSelects(key, name) {
		return false
	}
	if pinned, ok := parseVersion(value); ok && versionListed(moved, pinned) {
		return true
	}
	spec := map[string]any{directSections[0]: map[string]any{name: value}}
	for _, installed := range moved {
		if directMatches(spec, lock, name, installed) {
			return true
		}
	}
	return false
}

// resolutionSelects tells whether a resolution key is about name, for every
// parent or for one. "**/@scope/name" is about the package @scope/name.
func resolutionSelects(key, name string) bool {
	if resolutionSelectsAll(key, name) {
		return true
	}
	parent, ok := strings.CutSuffix(key, "/"+name)
	return ok && !strings.HasPrefix(parent[strings.LastIndex(parent, "/")+1:], "@")
}

// pinDirectWithResolution rewrites package.json for a direct dependency that a
// resolution also holds at a moved copy: the specs that select a moved copy
// and the resolutions go to the target together. It reports false, and changes
// nothing, when no resolution holds one.
func pinDirectWithResolution(manifestText, lock, name string, target version, resolutions map[string]string, moved []version) (string, bool, error) {
	existing, _, _, _, err := findResolutions(manifestText)
	if err != nil {
		return "", false, err
	}
	held := false
	for key, value := range existing {
		held = held || resolutionHoldsMoved(key, value, lock, name, moved)
	}
	if !held {
		return manifestText, false, nil
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(manifestText), &manifest); err != nil {
		return "", false, err
	}
	text := manifestText
	for _, section := range directSections {
		deps, _ := manifest[section].(map[string]any)
		only := map[string]any{section: map[string]any{name: deps[name]}}
		selectsMoved := false
		for _, installed := range moved {
			selectsMoved = selectsMoved || directMatches(only, lock, name, installed)
		}
		if !selectsMoved {
			continue
		}
		if text, err = setDependencySpec(text, section, name, target.String()); err != nil {
			return "", false, err
		}
	}
	pins := mergeResolutionPins(existing, resolutions, lock, name, target, moved)
	text, err = upsertResolutions(text, pins)
	return text, err == nil, err
}

type depEdge struct {
	parentDescriptor string
	parentName       string
	resolved         version
}

func dependencyEdges(lock, name string) []depEdge {
	stanzas := yarnStanzas(lock)
	resolved := map[string]version{}
	for _, stanza := range stanzas {
		if !stanza.versionOK {
			continue
		}
		for _, descriptor := range stanza.descriptors {
			pkg, rng, ok := splitDescriptor(descriptor)
			if ok && pkg == name {
				resolved[rng] = stanza.version
			}
		}
	}
	var edges []depEdge
	for _, stanza := range stanzas {
		rng, ok := stanza.deps[name]
		if !ok {
			continue
		}
		got, ok := resolved[rng]
		if !ok {
			continue
		}
		for _, descriptor := range stanza.descriptors {
			parent, _, ok := splitDescriptor(descriptor)
			if !ok {
				continue
			}
			edges = append(edges, depEdge{descriptor, parent, got})
		}
	}
	return edges
}

func selectorIsSafe(lock, parent, name string, target version, moved []version) bool {
	for _, edge := range dependencyEdges(lock, name) {
		if edge.parentName != parent {
			continue
		}
		if edge.resolved == target || versionListed(moved, edge.resolved) {
			continue
		}
		return false
	}
	return true
}

func verifyYarnEdges(before, after, name string, target version, moved []version) error {
	if err := verifyYarnMoved(before, after, name, target, moved); err != nil {
		return err
	}
	afterEdges := map[string]version{}
	for _, edge := range dependencyEdges(after, name) {
		afterEdges[edge.parentDescriptor] = edge.resolved
	}
	for _, edge := range dependencyEdges(before, name) {
		next, ok := afterEdges[edge.parentDescriptor]
		if versionListed(moved, edge.resolved) {
			if !ok || next != target {
				return fmt.Errorf("%s still resolves %s to %s", edge.parentDescriptor, name, next)
			}
			continue
		}
		if !ok || next != edge.resolved {
			return fmt.Errorf("%s changed %s from %s to %s", edge.parentDescriptor, name, edge.resolved, next)
		}
	}
	return nil
}

func raisedGoMinor(before, after string) bool {
	base, ok := directiveVersion(before, `(?m)^go (\S+)`)
	if !ok {
		return false
	}
	for _, pattern := range []string{`(?m)^go (\S+)`, `(?m)^toolchain go(\S+)`} {
		next, ok := directiveVersion(after, pattern)
		if !ok {
			continue
		}
		if next.major > base.major || (next.major == base.major && next.minor > base.minor) {
			return true
		}
	}
	return false
}

func directiveVersion(text, pattern string) (version, bool) {
	match := regexp.MustCompile(pattern).FindStringSubmatch(text)
	if match == nil {
		return version{}, false
	}
	return parseVersion(match[1])
}

func verifyYarnMoved(before, after, name string, target version, moved []version) error {
	if !lockHasVersion(after, name, target) {
		return fmt.Errorf("%s %s is not in the lockfile after the upgrade", name, target)
	}
	moving := map[version]bool{}
	for _, current := range moved {
		moving[current] = true
		if current != target && lockHasVersion(after, name, current) {
			return fmt.Errorf("%s %s is still in the lockfile", name, current)
		}
	}
	for _, current := range yarnVersions(before, name) {
		if moving[current] || current == target {
			continue
		}
		if !lockHasVersion(after, name, current) {
			return fmt.Errorf("%s %s was removed from the lockfile", name, current)
		}
	}
	return nil
}

func upsertResolutions(text string, resolutions map[string]string) (string, error) {
	if len(resolutions) == 0 {
		return text, nil
	}
	_, start, end, ok, err := findResolutions(text)
	if err != nil {
		return "", err
	}
	encoded := marshalResolutions(resolutions)
	if ok {
		return text[:start] + encoded + text[end:], nil
	}
	closeBrace := strings.LastIndex(text, "}")
	if closeBrace < 0 {
		return "", fmt.Errorf("package.json has no closing brace")
	}
	prefix := strings.TrimRight(text[:closeBrace], " \t\n")
	comma := ","
	if strings.HasSuffix(prefix, "{") || strings.HasSuffix(prefix, ",") {
		comma = ""
	}
	return prefix + comma + "\n  \"resolutions\": " + encoded + "\n" + text[closeBrace:], nil
}

// findResolutions reads the resolutions of the project itself, and where they
// are in the text. A script or a dependency can have the same name.
func findResolutions(text string) (map[string]string, int, int, bool, error) {
	open := strings.Index(text, "{")
	if open < 0 {
		return nil, 0, 0, false, fmt.Errorf("package.json is not an object")
	}
	start, end, ok, err := memberSpan(text, open, "resolutions")
	if err != nil || !ok {
		return nil, 0, 0, false, err
	}
	if text[start] != '{' {
		return nil, 0, 0, false, fmt.Errorf("resolutions is not an object")
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(text[start:end]), &parsed); err != nil {
		return nil, 0, 0, false, err
	}
	return parsed, start, end, true, nil
}

func marshalResolutions(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var buf strings.Builder
	buf.WriteString("{\n")
	for i, key := range keys {
		encodedKey, _ := json.Marshal(key)
		encodedValue, _ := json.Marshal(values[key])
		buf.WriteString("    ")
		buf.Write(encodedKey)
		buf.WriteString(": ")
		buf.Write(encodedValue)
		if i < len(keys)-1 {
			buf.WriteString(",")
		}
		buf.WriteString("\n")
	}
	buf.WriteString("  }")
	return buf.String()
}
