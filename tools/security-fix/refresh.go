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

// obsolete tells whether a fix the plan no longer has can be closed: a
// planned fix replaces it, or none of its advisories is still an open alert.
// A fix the planner could not evaluate, for example on a pseudo-version,
// still has an open alert and stays open.
func obsolete(pr pullRequest, needed []bump, openAlerts map[string]bool) bool {
	if replacedBy(pr, needed) {
		return true
	}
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

// replacedBy tells whether a planned fix makes everything this one does: the
// same package to a newer version, in every directory and for every advisory
// of its header. Closing it then lets the replacement open, which a helper
// image tag it reserves would otherwise block.
func replacedBy(pr pullRequest, needed []bump) bool {
	directories := headerValues(pr.Body, "Directory")
	advisories := headerValues(pr.Body, "Advisory")
	if len(directories) == 0 || len(advisories) == 0 {
		return false
	}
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
		if containsAll(item.directories, directories) && containsAll(item.vulnIDs, advisories) {
			return true
		}
	}
	return false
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

// refreshOwn closes the bot's fixes that are no longer needed, then rebuilds
// the ones that cannot merge. Closing goes first so the image tags of a
// closed fix are free for the rebuilds. It returns the number of failures and
// the closed pull requests; a dry run returns those it would close. The title
// and body of a rebuilt pull request are updated in prs too, since its Image
// lines are what reserve helper image tags when new fixes are planned.
func refreshOwn(root, repo string, author commitAuthor, prs, own []pullRequest, needed []bump, openAlerts map[string]bool, apply bool, floors map[string]version, claim func(bump)) (int, []pullRequest) {
	failures := 0
	var closed []pullRequest
	type kept struct {
		pr   pullRequest
		item bump
	}
	var keep []kept
	for _, pr := range own {
		if item, ok := neededFor(pr, needed); ok {
			keep = append(keep, kept{pr, item})
			continue
		}
		if !obsolete(pr, needed, openAlerts) {
			fmt.Printf("keep #%d: cannot tell whether %s still needs it\n", pr.Number, baseBranch)
			continue
		}
		if !apply {
			fmt.Printf("would close #%d: %s no longer needs it\n", pr.Number, baseBranch)
			closed = append(closed, pr)
			continue
		}
		if err := closeFix(repo, pr); err != nil {
			failures++
			fmt.Printf("failed to close #%d: %s\n", pr.Number, err)
			continue
		}
		closed = append(closed, pr)
	}
	for _, k := range keep {
		pr, item := k.pr, k.item
		if !apply {
			fmt.Printf("would rebuild #%d if it conflicts with %s\n", pr.Number, baseBranch)
			continue
		}
		state, err := mergeState(repo, pr.Number)
		if err != nil {
			failures++
			fmt.Printf("failed to read #%d: %s\n", pr.Number, err)
			continue
		}
		if !needsRebuild(state) {
			claim(item)
			continue
		}
		// Another fix that retags the same helper image goes first. Publishing
		// the image once for both would leave one of the fixes out of it.
		held, _ := imagesHeld(withoutPRs(prs, append([]pullRequest{pr}, closed...)))
		if conflict := imageConflict(item, held); conflict != "" {
			fmt.Printf("wait #%d: the %s image tag already has an open bump\n", pr.Number, conflict)
			continue
		}
		pushed, err := republish(root, repo, author, pr, &item, floors)
		if err != nil {
			failures++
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
				failures++
				fmt.Printf("failed to close #%d: %s\n", pr.Number, err)
				continue
			}
			closed = append(closed, pr)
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
	return failures, closed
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
	fmt.Printf("closed #%d: %s no longer needs it\n", pr.Number, baseBranch)
	return nil
}
