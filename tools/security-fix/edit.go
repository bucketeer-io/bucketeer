package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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

func incrementTag(text string) string {
	return tagRE.ReplaceAllStringFunc(text, func(line string) string {
		match := tagRE.FindStringSubmatch(line)
		patch, _ := strconv.Atoi(match[3])
		return "TAG=v" + match[1] + "." + match[2] + "." + strconv.Itoa(patch+1)
	})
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
	dev, _ := manifest["devDependencies"].(map[string]any)
	_, inDeps := deps[name]
	_, inDev := dev[name]
	return inDev && !inDeps
}

func minVersion(list []version) version {
	best := list[0]
	for _, item := range list[1:] {
		if item.less(best) {
			best = item
		}
	}
	return best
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
	pkg, _, fixedText, ok := parseTrivy(message)
	if !ok {
		return nil, "skip " + vulnID + ": the alert has no package or fixed version"
	}
	fixed, ok := parseVersion(fixedText)
	if !ok {
		return nil, "skip " + vulnID + ": fixed version " + fixedText + " is not a release"
	}
	if strings.HasSuffix(path, "go.mod") {
		name := pkg
		if pkg == "stdlib" || pkg == "std" {
			name = "stdlib"
		}
		if name != "stdlib" && !modulePath.MatchString(name) {
			return nil, "skip " + vulnID + ": unexpected module path " + name
		}
		ecosystem := "go"
		if name == "stdlib" {
			ecosystem = "stdlib"
		}
		return candidates(ecosystem, name, versions[name], []version{fixed}, vulnID, name == "stdlib"), ""
	}
	if strings.HasSuffix(path, "yarn.lock") {
		if !npmName.MatchString(pkg) {
			return nil, "skip " + vulnID + ": unexpected npm package " + pkg
		}
		directory := filepath.ToSlash(filepath.Dir(path))
		manifestPath := filepath.Join(root, filepath.FromSlash(directory), "package.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			return nil, "skip " + vulnID + ": " + directory + " has no package.json"
		}
		var manifest map[string]any
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, "skip " + vulnID + ": " + directory + " has no package.json"
		}
		if directDevOnly(manifest, pkg) {
			return nil, "skip " + vulnID + ": " + pkg + " is a dev dependency"
		}
		lock, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return nil, "skip " + vulnID + ": " + pkg + " is not in " + path
		}
		locked := yarnVersions(string(lock), pkg)
		if len(locked) == 0 {
			return nil, "skip " + vulnID + ": " + pkg + " is not in " + path
		}
		found := candidates("yarn", pkg, map[string]version{directory: minVersion(locked)}, []version{fixed}, vulnID, false)
		if len(found) == 0 {
			return nil, "skip " + pkg + " " + fixed.String() + ": already at the fixed version, or the bump is out of policy"
		}
		return found, ""
	}
	return nil, "skip " + vulnID + ": " + path + " is not a go.mod or a yarn.lock"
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

func rawsFromGovulncheck(message, vulnID string, advisory osvAdvisory, versions map[string]map[string]version, ignored map[string]bool) ([]raw, string) {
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
		return nil, "skip " + vulnID + ": the alert does not name the vulnerable package"
	}
	chosen := map[string]bool{}
	for _, pkg := range imports {
		if module := moduleForImport(pkg, modules); module != "" {
			chosen[module] = true
		}
	}
	if len(chosen) == 0 {
		return nil, "skip " + vulnID + ": no affected module matches the called package"
	}
	var raws []raw
	var notes []string
	for _, module := range sortedKeys(chosen) {
		ecosystem := "go"
		if module == "stdlib" {
			ecosystem = "stdlib"
		}
		found := candidates(ecosystem, module, versions[module], fixedVersions(advisory, module), vulnID, module == "stdlib")
		if len(found) == 0 {
			notes = append(notes, "skip "+module+" for "+vulnID+": already fixed, or the bump is out of policy")
		}
		raws = append(raws, found...)
	}
	return raws, strings.Join(notes, "; ")
}
