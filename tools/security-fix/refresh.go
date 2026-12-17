package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The bot's fix pull requests all change go.mod, go.sum or a lockfile, so
// merging one usually leaves the others conflicting with the base branch, or
// behind it where branch protection wants it up to date. Git cannot resolve
// those conflicts, so like Dependabot the bot rebuilds the fix on the current
// base branch instead. Merging a fix changes a manifest, which starts a scan
// and then this run, so the next fix is refreshed right after each merge.

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// onBase keeps the pull requests into base. One into another branch neither
// covers a fix nor holds an image tag for this one, and its fixes are left to
// the runs that scan that branch.
func onBase(prs []pullRequest, base string) []pullRequest {
	var out []pullRequest
	for _, pr := range prs {
		if pr.BaseRefName == base {
			out = append(out, pr)
		}
	}
	return out
}

// ownFixes are the open fix pull requests this bot opened.
func ownFixes(prs []pullRequest, bot string) []pullRequest {
	if bot == "" {
		return nil
	}
	var out []pullRequest
	for _, pr := range prs {
		if pr.Author == bot && pr.Number > 0 && strings.HasPrefix(pr.Body, "Security-Fix:") && strings.HasPrefix(pr.HeadRefName, "security-fix/") {
			out = append(out, pr)
		}
	}
	return out
}

func withoutPRs(prs, drop []pullRequest) []pullRequest {
	dropped := map[int]bool{}
	for _, pr := range drop {
		dropped[pr.Number] = true
	}
	var out []pullRequest
	for _, pr := range prs {
		if pr.Number == 0 || !dropped[pr.Number] {
			out = append(out, pr)
		}
	}
	return out
}

// neededFor finds the bump a pull request makes among the bumps the base
// branch still needs. The branch name holds the package and the target, so a
// pull request whose fix was replaced by a newer target has no match.
func neededFor(pr pullRequest, needed []bump) (bump, bool) {
	for _, item := range needed {
		if item.branch() == pr.HeadRefName {
			return item, true
		}
	}
	return bump{}, false
}

// needsRebuild is true for GitHub's mergeable_state values of a pull request
// that cannot merge as it is: dirty (conflicts) and behind (branch
// protection wants it up to date).
func needsRebuild(state string) bool {
	return state == "dirty" || state == "behind"
}

// resolved tells whether none of the advisories of the fix is still an open
// alert, so the base branch already has the fix. A fix the planner could not
// evaluate, for example on a pseudo-version, still has an open alert.
func resolved(pr pullRequest, openAlerts map[string]bool) bool {
	ids := headerValues(pr.Body, "Advisory")
	if len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if openAlerts[id] {
			return false
		}
	}
	return true
}

// covers tells whether a planned fix still makes everything the pull request
// does: every directory of its header, and every advisory of its header that
// is still an open alert. Rebuilding or replacing it with less would drop a
// fix that is still needed.
func covers(item bump, pr pullRequest, openAlerts map[string]bool) bool {
	directories := headerValues(pr.Body, "Directory")
	if len(directories) == 0 || !containsAll(item.directories, directories) {
		return false
	}
	var open []string
	for _, id := range headerValues(pr.Body, "Advisory") {
		if openAlerts[id] {
			open = append(open, id)
		}
	}
	return containsAll(item.vulnIDs, open)
}

// replacement finds a planned fix that replaces the pull request: the same
// package to a newer version, on the same release line for Go itself, that
// covers it. Closing it then lets the replacement open, which a helper image
// tag it reserves would otherwise block.
func replacement(pr pullRequest, needed []bump, openAlerts map[string]bool) (bump, bool) {
	for _, item := range needed {
		prefix := strings.TrimSuffix(item.branch(), item.target.String())
		rest, ok := strings.CutPrefix(pr.HeadRefName, prefix)
		if !ok {
			continue
		}
		target, isVersion := parseVersion(rest)
		if !isVersion || !target.less(item.target) {
			continue
		}
		// updateGoImages only moves a Dockerfile on the release line of the
		// target, so a newer line leaves the older one vulnerable.
		if item.ecosystem == "stdlib" && (target.major != item.target.major || target.minor != item.target.minor) {
			continue
		}
		if covers(item, pr, openAlerts) {
			return item, true
		}
	}
	return bump{}, false
}

// reservedByOther returns an image of item that another replacement already
// moves. Two predecessors of the same replacement share its images.
func reservedByOther(item bump, reserved map[string]string) string {
	for _, image := range item.images {
		if branch, ok := reserved[image]; ok && branch != item.branch() {
			return image
		}
	}
	return ""
}

// replacementsFirst moves the replacements of closed pull requests to the
// front, so the run limit never skips one after its predecessor is closed.
func replacementsFirst(bumps []bump, replacements map[string]bool) []bump {
	out := make([]bump, 0, len(bumps))
	for _, item := range bumps {
		if replacements[item.branch()] {
			out = append(out, item)
		}
	}
	for _, item := range bumps {
		if !replacements[item.branch()] {
			out = append(out, item)
		}
	}
	return out
}

func containsAll(set, values []string) bool {
	has := map[string]bool{}
	for _, value := range set {
		has[value] = true
	}
	for _, value := range values {
		if !has[value] {
			return false
		}
	}
	return true
}

// headerValues reads the lines with key of the header the bot writes at the
// top of the body, up to the first blank line.
func headerValues(body, key string) []string {
	var values []string
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		if line == "" {
			break
		}
		if value, ok := strings.CutPrefix(line, key+": "); ok && value != "" {
			values = append(values, value)
		}
	}
	return values
}

type refreshResult struct {
	failures int
	// closed are the pull requests closed, or that a dry run would close.
	closed []pullRequest
	// replacements are the branches of the planned fixes that replace a
	// closed pull request.
	replacements map[string]bool
}

// refreshOwn closes the bot's fixes that are no longer needed, then rebuilds
// the ones that cannot merge. Closing goes first so the image tags of a
// closed fix are free for the rebuilds. A fix is closed for a replacement
// only while the replacements fit in max, the run limit. The title and body
// of a rebuilt pull request are updated in prs too, since its Image lines
// are what reserve helper image tags when new fixes are planned.
func refreshOwn(root, repo string, author commitAuthor, prs, own []pullRequest, needed []bump, openAlerts map[string]bool, apply bool, max int, floors map[string]version, claim func(bump)) refreshResult {
	result := refreshResult{replacements: map[string]bool{}}
	type kept struct {
		pr   pullRequest
		item bump
	}
	var keep []kept
	closeFor := func(pr pullRequest, reason string) bool {
		if !apply {
			fmt.Printf("would close #%d: %s\n", pr.Number, reason)
		} else if err := closeFix(repo, pr); err != nil {
			result.failures++
			fmt.Printf("failed to close #%d: %s\n", pr.Number, err)
			return false
		} else {
			fmt.Printf("closed #%d: %s\n", pr.Number, reason)
		}
		result.closed = append(result.closed, pr)
		return true
	}
	// Fixes whose advisories are gone are closed first, so their image tags
	// are free for the replacements. A new alert that needs the same version
	// elsewhere then opens on its own.
	type replaced struct {
		pr   pullRequest
		item bump
	}
	var candidates []replaced
	for _, pr := range own {
		if resolved(pr, openAlerts) {
			closeFor(pr, baseBranch+" no longer needs it")
			continue
		}
		if item, ok := neededFor(pr, needed); ok {
			if !covers(item, pr, openAlerts) {
				fmt.Printf("keep #%d: the plan for %s no longer covers all of it\n", pr.Number, baseBranch)
				continue
			}
			keep = append(keep, kept{pr, item})
			continue
		}
		item, ok := replacement(pr, needed, openAlerts)
		if !ok {
			fmt.Printf("keep #%d: cannot tell whether %s still needs it\n", pr.Number, baseBranch)
			continue
		}
		candidates = append(candidates, replaced{pr, item})
	}
	// A replacement has to be able to open in this run: within the run limit,
	// and with no helper image tag held by a pull request it does not replace
	// or by another replacement.
	reserved := map[string]string{}
	for _, c := range candidates {
		pr, item, branch := c.pr, c.item, c.item.branch()
		if !result.replacements[branch] && len(result.replacements) >= max {
			fmt.Printf("keep #%d: its replacement %s is past the run limit of %d\n", pr.Number, item.title(), max)
			continue
		}
		others := result.closed
		for _, sibling := range candidates {
			if sibling.item.branch() == branch {
				others = append(others, sibling.pr)
			}
		}
		held, _ := imagesHeld(withoutPRs(prs, others))
		if conflict := imageConflict(item, held); conflict != "" {
			fmt.Printf("keep #%d: the %s image tag of its replacement already has an open bump\n", pr.Number, conflict)
			continue
		}
		if conflict := reservedByOther(item, reserved); conflict != "" {
			fmt.Printf("keep #%d: another replacement already moves the %s image tag\n", pr.Number, conflict)
			continue
		}
		if !closeFor(pr, "replaced by "+item.title()) {
			continue
		}
		result.replacements[branch] = true
		for _, image := range item.images {
			reserved[image] = branch
		}
	}
	for _, k := range keep {
		pr, item := k.pr, k.item
		if !apply {
			fmt.Printf("would rebuild #%d if it conflicts with %s\n", pr.Number, baseBranch)
			continue
		}
		state, err := mergeState(repo, pr.Number)
		if err != nil {
			result.failures++
			fmt.Printf("failed to read #%d: %s\n", pr.Number, err)
			continue
		}
		if !needsRebuild(state) {
			claim(item)
			continue
		}
		// Another fix that retags the same helper image goes first. Publishing
		// the image once for both would leave one of the fixes out of it.
		held, _ := imagesHeld(withoutPRs(prs, append([]pullRequest{pr}, result.closed...)))
		if conflict := imageConflict(item, held); conflict != "" {
			fmt.Printf("wait #%d: the %s image tag already has an open bump\n", pr.Number, conflict)
			continue
		}
		pushed, err := republish(root, repo, author, pr, &item, floors)
		if err != nil {
			result.failures++
			fmt.Printf("failed to rebuild #%d: %s\n", pr.Number, err)
			if resetErr := resetWorktree(root); resetErr != nil {
				fmt.Printf("could not reset the worktree: %s\n", resetErr)
			}
		}
		if !pushed {
			if err != nil {
				continue
			}
			if err := closeFix(repo, pr); err != nil {
				result.failures++
				fmt.Printf("failed to close #%d: %s\n", pr.Number, err)
				continue
			}
			result.closed = append(result.closed, pr)
			continue
		}
		// The branch now retags these images even when the body edit failed.
		for i := range prs {
			if prs[i].Number == pr.Number {
				prs[i].Title, prs[i].Body = item.title(), item.body()
			}
		}
		claim(item)
	}
	return result
}

// mergeState reads mergeable_state. GitHub computes it in the background
// after the base branch moves and reports "unknown" until then. Still unknown
// after the retries is an error, so the run fails instead of leaving a
// conflicting fix until the next scan.
func mergeState(repo string, number int) (string, error) {
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			time.Sleep(3 * time.Second)
		}
		payload, err := ghJSON("", "api", "repos/"+repo+"/pulls/"+strconv.Itoa(number))
		if err != nil {
			return "", err
		}
		var pull struct {
			MergeableState string `json:"mergeable_state"`
		}
		if err := json.Unmarshal(payload, &pull); err != nil {
			return "", err
		}
		if pull.MergeableState != "unknown" {
			return pull.MergeableState, nil
		}
	}
	return "", fmt.Errorf("GitHub has not computed whether #%d can merge", number)
}

// republish rebuilds the fix on the current base branch and replaces the
// pull request's branch with it. It returns whether the branch was pushed,
// which is false when the base branch already has the change, and true with
// an error when only the title and body edit failed.
func republish(root, repo string, author commitAuthor, pr pullRequest, item *bump, floors map[string]version) (bool, error) {
	if !commitSHA.MatchString(pr.HeadSHA) {
		return false, fmt.Errorf("unexpected head commit %q", pr.HeadSHA)
	}
	if err := resetWorktree(root); err != nil {
		return false, err
	}
	if err := applyBump(root, item, floors); err != nil {
		return false, err
	}
	status, err := gitText(root, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(status) == "" {
		return false, nil
	}
	branch := item.branch()
	if err := run(root, nil, "git", "checkout", "-B", branch); err != nil {
		return false, err
	}
	if err := run(root, nil, "git", "-c", "user.name="+author.name, "-c", "user.email="+author.email, "commit", "-am", item.title()); err != nil {
		return false, err
	}
	// The branch is only replaced while it is still where the pull request was
	// read, so a commit someone pushed in between is not lost.
	lease := "--force-with-lease=refs/heads/" + branch + ":" + pr.HeadSHA
	if err := run(root, nil, "git", "push", lease, "origin", "HEAD:refs/heads/"+branch); err != nil {
		return false, err
	}
	if err := run(root, nil, "gh", "pr", "edit", strconv.Itoa(pr.Number), "--repo", repo, "--title", item.title(), "--body", item.body()); err != nil {
		return true, err
	}
	fmt.Printf("rebuilt #%d on %s\n", pr.Number, baseBranch)
	return true, nil
}

// closeFix closes a fix the base branch no longer needs: it already has the
// fixed version, or a planned fix to a newer version covers the same
// directories and advisories. The notify action does not post when the bot
// itself closes the pull request.
func closeFix(repo string, pr pullRequest) error {
	comment := fmt.Sprintf("Closing: `%s` no longer needs this fix. It already has the fixed version, or a fix to a newer version covers the same directories and advisories.", baseBranch)
	if err := run("", nil, "gh", "pr", "close", strconv.Itoa(pr.Number), "--repo", repo, "--delete-branch", "--comment", comment); err != nil {
		return err
	}
	return nil
}
