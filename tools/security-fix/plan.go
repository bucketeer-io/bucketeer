// Command security-fix opens one pull request per fix the daily security scan found.
//
// A patch is marked for auto-merge. A minor of a 1.x module, and a small minor
// bump of a 0.x module, is opened for a person. Anything else is left as an alert.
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
	botName           = "bucketeer-release-bot[bot]"
	botEmail          = "305700469+bucketeer-release-bot[bot]@users.noreply.github.com"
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

func alreadyRequested(texts []string, name string, target version) bool {
	for _, text := range texts {
		lowered := strings.ToLower(text)
		if !versionTokenPresent(lowered, target) {
			continue
		}
		if name == "stdlib" {
			if regexp.MustCompile(`\bbump go\b`).MatchString(lowered) {
				return true
			}
			continue
		}
		if strings.Contains(lowered, strings.ToLower(name)) {
			return true
		}
	}
	return false
}

func branchName(ecosystem, name string, target version) string {
	slug := name
	if ecosystem == "stdlib" {
		slug = "go"
	}
	slug = strings.ReplaceAll(slug, "/", "-")
	slug = strings.ReplaceAll(slug, "@", "")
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
}

type bump struct {
	ecosystem   string
	name        string
	current     version
	target      version
	action      string
	directories []string
	vulnIDs     []string
}

func (b bump) branch() string { return branchName(b.ecosystem, b.name, b.target) }

func (b bump) title() string {
	if b.ecosystem == "stdlib" {
		return fmt.Sprintf("build: bump Go from %s to %s", b.current, b.target)
	}
	if b.ecosystem == "yarn" && len(b.directories) == 1 {
		where := ""
		if b.directories[0] != "." {
			where = " in /" + b.directories[0]
		}
		return fmt.Sprintf("build(deps): bump %s from %s to %s%s", b.name, b.current, b.target, where)
	}
	return fmt.Sprintf("build(deps): bump %s from %s to %s", b.name, b.current, b.target)
}

func (b bump) body() string {
	marker := markerMinor
	follow := "This is not a patch, so it needs a person to merge it."
	if b.action == "patch" {
		marker = markerPatch
		follow = "This is a patch, so it is set to auto-merge when CI passes."
	}
	return fmt.Sprintf("%s\n\n## Summary\n\nThe daily security scan found %s in `%s` %s, fixed in %s. %s\n\n## Test plan\n\n- [ ] CI passes\n",
		marker, strings.Join(b.vulnIDs, ", "), b.name, b.current, b.target, follow)
}

func groupBumps(raws []raw, openTexts []string, branches map[string]bool) ([]bump, []string) {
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
		for _, item := range items {
			if item.current.less(current) {
				current = item.current
			}
			if item.action == "minor" {
				action = "minor"
			}
			dirs[item.directory] = true
			ids[item.vulnID] = true
		}
		b := bump{
			ecosystem: k.ecosystem, name: k.name, current: current, target: k.target, action: action,
			directories: sortedKeys(dirs), vulnIDs: sortedKeys(ids),
		}
		if branches[b.branch()] || alreadyRequested(openTexts, k.name, k.target) {
			skipped = append(skipped, fmt.Sprintf("skip %s %s: a pull request already exists", k.name, k.target))
			continue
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

func candidates(ecosystem, name string, versions map[string]version, fixes []version, vulnID string, toolchain bool) []raw {
	var out []raw
	for directory, current := range versions {
		target, action, ok := chooseTarget(current, fixes, toolchain)
		if !ok {
			continue
		}
		out = append(out, raw{ecosystem, name, current, target, action, directory, vulnID})
	}
	return out
}
