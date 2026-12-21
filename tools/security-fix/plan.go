// Command security-fix opens one pull request per fix the daily security scan found.
//
// A patch, a minor of a 1.x module, and a small minor bump of a 0.x module are
// opened and auto-merged once CI passes. Anything else is left as an alert and
// reported as needing a person.
package main

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	maxPRs = 5
	// golang.org/x releases ship security fixes as 0.x minor bumps (0.62.0 to
	// 0.64.0). A jump of hundreds of minors is a different release line.
	maxZeroMinorDelta = 10
	markerPatch       = "Security-Fix: patch"
	markerMinor       = "Security-Fix: minor"

	// A note that starts with this is a finding the bot cannot fix. It is
	// reported to Slack, unlike a "skip" note, which needs nothing from anyone.
	attentionPrefix = "needs a person: "
	reasonMajor     = "the fix needs a new major version"
	reasonGoMinor   = "the fix needs a new Go minor version"
	reasonLargeJump = "the fix is more than 10 minor versions away"
	reasonNoFix     = "there is no fixed release yet"
	reasonNoRelease = "its version in the go.mod is not a release the bot can compare"
)

var (
	goVulnID   = regexp.MustCompile(`^GO-\d{4}-\d+$`)
	npmName    = regexp.MustCompile(`^(?:@[A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+$`)
	modulePath = regexp.MustCompile(`^[A-Za-z0-9][-A-Za-z0-9._]*(?:/[A-Za-z0-9][-A-Za-z0-9._]*)+$`)
	ignoreID   = regexp.MustCompile(`(?m)^[A-Z]+-[A-Za-z0-9-]+`)
	calledRE   = regexp.MustCompile(`packages? \(([^)]+)\)`)
)

type version struct {
	major, minor, patch int
}

func (v version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
}

func (v version) less(o version) bool {
	if v.major != o.major {
		return v.major < o.major
	}
	if v.minor != o.minor {
		return v.minor < o.minor
	}
	return v.patch < o.patch
}

func parseVersion(value string) (version, bool) {
	text := strings.TrimSpace(value)
	text = strings.TrimPrefix(text, "v")
	text = strings.TrimPrefix(text, "V")
	text = strings.TrimSuffix(text, "+incompatible")
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	nums := [3]int{}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return version{}, false
		}
		nums[i] = n
	}
	return version{nums[0], nums[1], nums[2]}, true
}

func chooseTarget(current version, fixes []version, toolchain bool) (version, string, bool) {
	var newer []version
	for _, fix := range fixes {
		if current.less(fix) {
			newer = append(newer, fix)
		}
	}
	sort.Slice(newer, func(i, j int) bool { return newer[i].less(newer[j]) })
	if len(newer) == 0 {
		return version{}, "", false
	}
	for _, fix := range newer {
		if fix.major == current.major && fix.minor == current.minor {
			return fix, "patch", true
		}
	}
	if toolchain {
		return version{}, "", false
	}
	var sameMajor []version
	for _, fix := range newer {
		if fix.major == current.major {
			sameMajor = append(sameMajor, fix)
		}
	}
	if len(sameMajor) == 0 {
		return version{}, "", false
	}
	target := sameMajor[0]
	if current.major == 0 && target.minor-current.minor > maxZeroMinorDelta {
		return version{}, "", false
	}
	return target, "minor", true
}

func versionTokenPresent(text string, v version) bool {
	raw := v.String()
	for i := 0; i+len(raw) <= len(text); {
		j := strings.Index(text[i:], raw)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isVersionByte(text[j-1])
		after := j + len(raw)
		afterOK := after == len(text) || !isVersionByte(text[after])
		if before && afterOK {
			return true
		}
		i = j + 1
	}
	return false
}

func isVersionByte(b byte) bool {
	return b == '.' || (b >= '0' && b <= '9')
}

// requestsBump reports whether a pull request is asking for this dependency at
// this version. The destination has to be on the same line as the package
// name, in the title or in the summary above the release notes. A version
// mentioned only inside those notes is a different release line.
func requestsBump(title, body, name string, target version) bool {
	if lineRequests(title, name, target) {
		return true
	}
	if i := strings.Index(strings.ToLower(body), "<details>"); i >= 0 {
		body = body[:i]
	}
	for _, line := range strings.Split(body, "\n") {
		if lineRequests(line, name, target) {
			return true
		}
	}
	return false
}

func lineRequests(line, name string, target version) bool {
	if tableDestination(line, name, target) {
		return true
	}
	return namesPackage(line, name) && hasDestination(line, target)
}

func namesPackage(text, name string) bool {
	lower := strings.ToLower(text)
	if name == "stdlib" {
		return regexp.MustCompile(`\bbump go\b`).MatchString(lower)
	}
	needle := strings.ToLower(name)
	for i := 0; i+len(needle) <= len(lower); {
		j := strings.Index(lower[i:], needle)
		if j < 0 {
			return false
		}
		j += i
		end := j + len(needle)
		beforeOK := j == 0 || !isNameByte(lower[j-1])
		afterOK := end == len(lower) || !isNameByte(lower[end])
		if beforeOK && afterOK {
			return true
		}
		i = j + 1
	}
	return false
}

func isNameByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '.' || b == '-' || b == '_' || b == '/' || b == '@'
}

func hasDestination(line string, target version) bool {
	lower := strings.ToLower(line)
	raw := target.String()
	for _, prefix := range []string{"to v", "to "} {
		needle := prefix + raw
		start := 0
		for start < len(lower) {
			j := strings.Index(lower[start:], needle)
			if j < 0 {
				break
			}
			j += start
			end := j + len(needle)
			if end == len(lower) || !isVersionByte(lower[end]) {
				return true
			}
			start = j + 1
		}
	}
	return false
}

func tableDestination(line, name string, target version) bool {
	if strings.Count(line, "|") < 3 {
		return false
	}
	var cells []string
	for _, cell := range strings.Split(line, "|") {
		cell = strings.TrimSpace(cell)
		if cell != "" {
			cells = append(cells, cell)
		}
	}
	if len(cells) < 3 || !namesPackage(cells[0], name) {
		return false
	}
	return versionTokenPresent(cells[len(cells)-1], target)
}

func branchName(ecosystem, name string, target version) string {
	slug := name
	if ecosystem == "stdlib" {
		slug = "go"
	}
	slug = strings.ReplaceAll(slug, "/", "-")
	slug = strings.ReplaceAll(slug, "@", "")
	// A pnpm fix gets a namespace of its own, so it never shares a branch
	// with a yarn fix of the same package, which has the same npm header.
	if ecosystem == "pnpm" {
		slug = "pnpm/" + slug
	}
	return "security-fix/" + slug + "-" + target.String()
}

type raw struct {
	ecosystem string
	name      string
	current   version
	target    version
	action    string
	directory string
	vulnID    string
	// fixes are every fixed release the advisory lists, one per release line.
	fixes []version
}

func (r raw) allFixes() []version {
	if len(r.fixes) == 0 {
		return []version{r.target}
	}
	return r.fixes
}

// fixedBy reports whether target is past the advisory. An advisory lists one
// fixed release per release line it affects, so the target is fixed when its
// own line has a fix at or below it, or when it is past every listed fix.
// A line with no listed fix, below the highest one, is treated as affected.
func fixedBy(fixes []version, target version) bool {
	var highest version
	for _, fix := range fixes {
		if fix.major == target.major && fix.minor == target.minor && !target.less(fix) {
			return true
		}
		if highest.less(fix) {
			highest = fix
		}
	}
	return len(fixes) > 0 && !target.less(highest)
}

type bump struct {
	ecosystem   string
	name        string
	current     version
	target      version
	action      string
	directories []string
	vulnIDs     []string
	// images are helper-image directories whose Makefile TAG this bump
	// increments. A later bump that needs one of them waits for the next run.
	images    []string
	imageTags map[string]version
}

func (b bump) branch() string { return branchName(b.ecosystem, b.name, b.target) }

func (b bump) title() string {
	if b.ecosystem == "stdlib" {
		return fmt.Sprintf("build: bump Go from %s to %s", b.current, b.target)
	}
	if (b.ecosystem == "yarn" || b.ecosystem == "pnpm") && len(b.directories) == 1 {
		where := ""
		if b.directories[0] != "." {
			where = " in /" + b.directories[0]
		}
		return fmt.Sprintf("build(deps): bump %s from %s to %s%s", b.name, b.current, b.target, where)
	}
	return fmt.Sprintf("build(deps): bump %s from %s to %s", b.name, b.current, b.target)
}

func (b bump) ecosystemLabel() string {
	switch b.ecosystem {
	case "stdlib":
		return "Go"
	case "go":
		return "Go module"
	case "yarn", "pnpm":
		return "npm"
	default:
		return b.ecosystem
	}
}

func (b bump) packageLabel() string {
	if b.ecosystem == "stdlib" {
		return "go"
	}
	return b.name
}

func (b bump) body() string {
	marker := markerMinor
	if b.action == "patch" {
		marker = markerPatch
	}
	follow := "It is set to auto-merge when CI passes."
	if foundBy != "" {
		follow += "\n\n" + foundBy
	}
	// The lines up to the first blank line are read by the Slack
	// notification workflow, which only trusts them on the bot's pull requests.
	var text strings.Builder
	fmt.Fprintf(&text, "%s\nAdvisories: %d\n", marker, len(b.vulnIDs))
	fmt.Fprintf(&text, "Ecosystem: %s\nPackage: %s\nFrom: %s\nTo: %s\n", b.ecosystemLabel(), b.packageLabel(), b.current, b.target)
	for _, id := range b.vulnIDs {
		fmt.Fprintf(&text, "Advisory: %s\n", id)
	}
	for _, directory := range b.directories {
		fmt.Fprintf(&text, "Directory: %s\n", directory)
	}
	for _, image := range b.images {
		if tag, ok := b.imageTags[image]; ok {
			fmt.Fprintf(&text, "Image: %s v%s\n", image, tag)
			continue
		}
		fmt.Fprintf(&text, "Image: %s\n", image)
	}
	fmt.Fprintf(&text, "\n## Summary\n\nThe daily security scan found %s in `%s` %s, fixed in %s. %s\n\n## Test plan\n\n- [ ] CI passes\n",
		strings.Join(b.vulnIDs, ", "), b.name, b.current, b.target, follow)
	return text.String()
}

// consolidate picks one target per dependency and directory. Two advisories
// that fix 1.20.1 in 1.20.2 and 1.20.3 become one bump to 1.20.3, and the
// merge policy is calculated again for that target. The target has to fix
// every advisory it lists: the highest single fix can land on a release line
// another advisory still affects. When no allowed target fixes all of them,
// the one that fixes the most is used and the rest stay as alerts.
func consolidate(raws []raw) []raw {
	type key struct {
		ecosystem, name, directory string
		current                    version
	}
	grouped := map[key][]raw{}
	var order []key
	for _, item := range raws {
		// The installed version is part of the key. Two copies of one package
		// can need different targets, and classifying both from the first
		// copy can mark a minor bump as a patch.
		k := key{item.ecosystem, item.name, item.directory, item.current}
		if _, ok := grouped[k]; !ok {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], item)
	}
	var out []raw
	for _, k := range order {
		items := grouped[k]
		seen := map[version]bool{}
		var options []version
		for _, item := range items {
			for _, fix := range item.allFixes() {
				if !seen[fix] {
					seen[fix] = true
					options = append(options, fix)
				}
			}
		}
		sort.Slice(options, func(i, j int) bool { return options[i].less(options[j]) })
		bestCount := 0
		var target version
		var action string
		for _, option := range options {
			got, gotAction, ok := chooseTarget(k.current, []version{option}, k.ecosystem == "stdlib")
			if !ok || got != option {
				continue
			}
			count := 0
			for _, item := range items {
				if fixedBy(item.allFixes(), option) {
					count++
				}
			}
			if count > bestCount {
				bestCount, target, action = count, option, gotAction
			}
		}
		if bestCount == 0 {
			out = append(out, items...)
			continue
		}
		ids := map[string]bool{}
		for _, item := range items {
			if fixedBy(item.allFixes(), target) {
				ids[item.vulnID] = true
			}
		}
		for _, id := range sortedKeys(ids) {
			out = append(out, raw{
				ecosystem: k.ecosystem, name: k.name, current: k.current,
				target: target, action: action, directory: k.directory, vulnID: id,
			})
		}
	}
	return out
}

func groupBumps(raws []raw, prs []pullRequest) ([]bump, []string) {
	type key struct {
		ecosystem, name string
		target          version
	}
	grouped := map[key][]raw{}
	var order []key
	for _, item := range raws {
		k := key{item.ecosystem, item.name, item.target}
		if _, ok := grouped[k]; !ok {
			order = append(order, k)
		}
		grouped[k] = append(grouped[k], item)
	}
	var bumps []bump
	var skipped []string
	for _, k := range order {
		items := grouped[k]
		current := items[0].current
		action := "patch"
		dirs := map[string]bool{}
		ids := map[string]bool{}
		covered := false
		for _, item := range items {
			if directoryCovered(prs, k.ecosystem, k.name, k.target, item.directory) {
				covered = true
				continue
			}
			if len(dirs) == 0 || item.current.less(current) {
				current = item.current
			}
			if item.action == "minor" {
				action = "minor"
			}
			dirs[item.directory] = true
			ids[item.vulnID] = true
		}
		if len(dirs) == 0 {
			skipped = append(skipped, fmt.Sprintf("skip %s %s: a pull request already exists", k.name, k.target))
			continue
		}
		if covered {
			skipped = append(skipped, fmt.Sprintf("skip %s %s in directories a pull request already covers", k.name, k.target))
		}
		b := bump{
			ecosystem: k.ecosystem, name: k.name, current: current, target: k.target, action: action,
			directories: sortedKeys(dirs), vulnIDs: sortedKeys(ids),
		}
		bumps = append(bumps, b)
	}
	sort.Slice(bumps, func(i, j int) bool {
		if (bumps[i].action != "patch") != (bumps[j].action != "patch") {
			return bumps[i].action == "patch"
		}
		if bumps[i].name != bumps[j].name {
			return bumps[i].name < bumps[j].name
		}
		return bumps[i].target.less(bumps[j].target)
	})
	return bumps, skipped
}

var (
	directoryMention = regexp.MustCompile(`(?i)\bin (?:the )?(/[A-Za-z0-9._/-]*)`)
	directoryLine    = regexp.MustCompile(`(?m)^Directory: ([A-Za-z0-9._/-]+)$`)
)

func mentionedDirectories(title, body string) []string {
	text := title + "\n" + body
	if i := strings.Index(strings.ToLower(text), "<details>"); i >= 0 {
		text = text[:i]
	}
	seen := map[string]bool{}
	for _, match := range directoryMention.FindAllStringSubmatch(text, -1) {
		directory := strings.Trim(match[1], "/")
		if directory == "" {
			directory = "."
		}
		seen[directory] = true
	}
	for _, match := range directoryLine.FindAllStringSubmatch(text, -1) {
		seen[match[1]] = true
	}
	return sortedKeys(seen)
}

// botBranchFits tells whether a pull request can be the fix of ecosystem.
// The bot's own branches name the package manager: yarn and pnpm fixes share
// the npm header, and only a pnpm fix lives under security-fix/pnpm/.
// Anyone else's pull request, such as Dependabot's, is taken as it is.
func botBranchFits(pr pullRequest, ecosystem string) bool {
	if !strings.HasPrefix(pr.HeadRefName, "security-fix/") {
		return true
	}
	return strings.HasPrefix(pr.HeadRefName, "security-fix/pnpm/") == (ecosystem == "pnpm")
}

func directoryCovered(prs []pullRequest, ecosystem, name string, target version, directory string) bool {
	for _, pr := range prs {
		if !botBranchFits(pr, ecosystem) || !requestsBump(pr.Title, pr.Body, name, target) {
			continue
		}
		mentioned := mentionedDirectories(pr.Title, pr.Body)
		if len(mentioned) == 0 {
			// Go itself is one version for the whole repository. Any other
			// pull request without a directory is Dependabot's root manifest.
			if name == "stdlib" {
				return true
			}
			mentioned = []string{"."}
		}
		for _, item := range mentioned {
			if item == directory {
				return true
			}
		}
	}
	return false
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func isStdlibImport(pkg string) bool {
	return !strings.Contains(strings.Split(pkg, "/")[0], ".")
}

func calledPackages(message string) []string {
	match := calledRE.FindStringSubmatch(message)
	if match == nil {
		return nil
	}
	parts := regexp.MustCompile(`, | and `).Split(match[1], -1)
	var out []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func moduleForImport(pkg string, modules map[string]bool) string {
	if isStdlibImport(pkg) {
		if modules["stdlib"] {
			return "stdlib"
		}
		return ""
	}
	best := ""
	for name := range modules {
		if name == "stdlib" {
			continue
		}
		if pkg == name || strings.HasPrefix(pkg, name+"/") {
			if len(name) > len(best) {
				best = name
			}
		}
	}
	return best
}

func heldModule(name string) bool {
	// .github/dependabot.yaml freezes github.com/hashicorp/* until the
	// signing credentials in HCSEC-2026-64 are rotated.
	return name == "github.com/hashicorp" || strings.HasPrefix(name, "github.com/hashicorp/")
}

// outOfPolicy says why an installed version has no fix the bot may open: the
// reason a person has to make the bump. Every directory counts on its own,
// because a fix opened for one does not move another to a different release
// line. It is empty when each installed version is fixed or has an allowed
// fix.
func outOfPolicy(installed map[string]version, fixes []version, toolchain bool) string {
	reason, _ := blockedDirectories(installed, fixes, toolchain)
	return reason
}

// blockedDirectories is outOfPolicy with the directories the reason covers.
func blockedDirectories(installed map[string]version, fixes []version, toolchain bool) (string, []string) {
	directories := make([]string, 0, len(installed))
	for directory := range installed {
		directories = append(directories, directory)
	}
	sort.Strings(directories)
	if len(installed) > 0 && len(fixes) == 0 {
		return reasonNoFix, directories
	}
	reasons := map[string][]string{}
	for _, directory := range directories {
		current := installed[directory]
		if fixedBy(fixes, current) {
			continue
		}
		if _, _, ok := chooseTarget(current, fixes, toolchain); ok {
			continue
		}
		newer := false
		sameMajor := false
		for _, fix := range fixes {
			if current.less(fix) {
				newer = true
				sameMajor = sameMajor || fix.major == current.major
			}
		}
		switch {
		case !newer:
		case toolchain:
			reasons[reasonGoMinor] = append(reasons[reasonGoMinor], directory)
		case !sameMajor:
			reasons[reasonMajor] = append(reasons[reasonMajor], directory)
		default:
			reasons[reasonLargeJump] = append(reasons[reasonLargeJump], directory)
		}
	}
	for _, reason := range []string{reasonMajor, reasonGoMinor, reasonLargeJump} {
		if len(reasons[reason]) > 0 {
			return reason, reasons[reason]
		}
	}
	return "", nil
}

// inDirectories names where a reason applies, for when fixes were opened for
// the other directories.
func inDirectories(reason string, directories []string) string {
	shown := make([]string, len(directories))
	for i, directory := range directories {
		shown[i] = "/" + directory
		if directory == "." {
			shown[i] = "/"
		}
	}
	return reason + " (in " + strings.Join(shown, ", ") + ")"
}

func candidates(ecosystem, name string, versions map[string]version, fixes []version, vulnID string, toolchain bool) []raw {
	if heldModule(name) {
		return nil
	}
	var out []raw
	for directory, current := range versions {
		target, action, ok := chooseTarget(current, fixes, toolchain)
		if !ok {
			continue
		}
		out = append(out, raw{ecosystem, name, current, target, action, directory, vulnID, fixes})
	}
	return out
}
