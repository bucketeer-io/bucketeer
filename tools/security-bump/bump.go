package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

const (
	branchName = "ci/bump-bucketeer-security-actions"
	workflows  = ".github/workflows"

	// The first line of the pull request. security-auto-merge only merges the
	// first one; the callers' job condition does not match the second.
	autoMarker   = "Security-Bump: "
	manualMarker = "Security-Bump-Manual: "
)

// reference is a pinned use of this repository's workflows and actions. The
// security-auto-merge action checks the diff with the same pattern.
var reference = regexp.MustCompile(`((?:^|[^A-Za-z0-9._/-])bucketeer-io/bucketeer/\.github/[A-Za-z0-9._/-]+@)([0-9a-f]{40})\b`)

func replaceSHA(text, sha string) string {
	return reference.ReplaceAllString(text, "${1}"+sha)
}

type file struct {
	mode, content string
}

// pinned lists the different commits the files refer to.
func pinned(files map[string]file) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		for _, match := range reference.FindAllStringSubmatch(f.content, -1) {
			if !seen[match[2]] {
				seen[match[2]] = true
				out = append(out, match[2])
			}
		}
	}
	sort.Strings(out)
	return out
}

// readWorkflows returns the workflow files of a commit, or none when the
// repository has no workflows.
func readWorkflows(c client, repo, sha string) (map[string]file, error) {
	var data struct {
		Repository struct {
			Object struct {
				Entries []struct {
					Name   string
					Mode   int
					Object struct {
						Text        *string
						IsTruncated bool
					}
				}
			}
		}
	}
	_, name, _ := strings.Cut(repo, "/")
	err := c.graphql(`query($owner: String!, $name: String!, $path: String!) {
		repository(owner: $owner, name: $name) { object(expression: $path) { ... on Tree { entries {
			name mode object { ... on Blob { text isTruncated } }
		} } } }
	}`, map[string]any{"owner": owner, "name": name, "path": sha + ":" + workflows}, &data)
	if err != nil {
		return nil, err
	}
	files := map[string]file{}
	for _, entry := range data.Repository.Object.Entries {
		mode := fmt.Sprintf("%o", entry.Mode)
		if !strings.HasPrefix(mode, "100") || !strings.HasSuffix(entry.Name, ".yaml") && !strings.HasSuffix(entry.Name, ".yml") {
			continue
		}
		if entry.Object.Text == nil || entry.Object.IsTruncated {
			return nil, fmt.Errorf("%s/%s could not be read as text", workflows, entry.Name)
		}
		files[workflows+"/"+entry.Name] = file{mode, *entry.Object.Text}
	}
	return files, nil
}

type pullRequest struct {
	Number    int
	Title     string
	Body      string
	HTMLURL   string `json:"html_url"`
	NodeID    string `json:"node_id"`
	CreatedAt string `json:"created_at"`
	MergedAt  string `json:"merged_at"`
	User      struct{ Login string }
	Labels    []struct{ Name string }
	Base      struct{ Ref string }
	Head      struct{ SHA string }

	// Only in the response for a single pull request.
	MergeableState string `json:"mergeable_state"`
	AutoMerge      any    `json:"auto_merge"`
}

// target is the commit a bump pull request moves to, from its first line.
func (pr pullRequest) target() string {
	line, _, _ := strings.Cut(strings.ReplaceAll(pr.Body, "\r", ""), "\n")
	for _, marker := range []string{autoMarker, manualMarker} {
		if sha, ok := strings.CutPrefix(line, marker); ok && commitSHA.MatchString(sha) {
			return sha
		}
	}
	return ""
}

// bumpPRs lists the bot's pull requests from the bump branch.
func bumpPRs(c client, repo repository, state string) ([]pullRequest, error) {
	var prs, own []pullRequest
	err := c.get("/repos/"+repo.FullName+"/pulls?per_page=100&state="+state+"&base="+repo.DefaultBranch+"&head="+owner+":"+branchName, &prs)
	for _, pr := range prs {
		if pr.User.Login == bot {
			own = append(own, pr)
		}
	}
	return own, err
}

// callerChange is a change of the shared code that needs more than a new SHA.
type callerChange struct {
	number       int
	url, details string
}

func pullRequestText(old, new string, commits []commit, changes []callerChange) (title, body string) {
	var b strings.Builder
	if len(changes) > 0 {
		b.WriteString(manualMarker + new + "\n\n")
		b.WriteString("**Do not merge this as it is.** The new version also needs changes in this repository's workflows. Add them to this branch, then merge it by hand.\n")
		for _, change := range changes {
			fmt.Fprintf(&b, "\nFrom [bucketeer #%d](%s):\n\n", change.number, change.url)
			if change.details == "" {
				b.WriteString("See that pull request for what to change.\n")
				continue
			}
			// Fenced, so nothing in it mentions a user or closes an issue here.
			fence := "~~~"
			for strings.Contains(change.details, fence) {
				fence += "~"
			}
			b.WriteString(fence + "text\n" + change.details + "\n" + fence + "\n")
		}
	} else {
		b.WriteString(autoMarker + new + "\n\n")
		b.WriteString("Moves the shared security workflows and actions to a newer commit of bucketeer. Only the pinned SHA changes. This merges on its own once the other checks pass.\n")
	}
	fmt.Fprintf(&b, "\n[Compare %s...%s](https://github.com/%s/compare/%s...%s)\n\nChanges to the shared code:\n\n",
		short(old), short(new), source, old, new)
	for i, c := range commits {
		if i == 50 {
			fmt.Fprintf(&b, "- and %d more\n", len(commits)-i)
			break
		}
		// In a code span, so "#123" is not taken for an issue of this repository.
		fmt.Fprintf(&b, "- [%s](https://github.com/%s/commit/%s) `%s`\n", short(c.sha), source, c.sha, strings.ReplaceAll(c.subject, "`", "'"))
	}
	return "ci: bump the bucketeer security actions to " + short(new), b.String()
}

// callerSection is the "Caller changes" section of a pull request body.
func callerSection(body string) string {
	var out []string
	inside := false
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		heading := strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ")
		if heading && inside {
			break
		}
		if heading && strings.EqualFold(strings.TrimSpace(strings.TrimLeft(line, "#")), "caller changes") {
			inside = true
			continue
		}
		if inside {
			out = append(out, line)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// bumper moves repositories to one commit of the shared code.
type bumper struct {
	history history
	source  client // reads the pull requests of bucketeer itself
	target  string
	apply   bool
	// automatic is false when a person started the run. Only such a run opens
	// a pull request again that was closed without merging.
	automatic bool
	changes   map[string][]callerChange // by commit
}

// callerChanges finds the labelled pull requests among commits. A repository
// that skipped a labelled version still has its commit in the range.
func (b *bumper) callerChanges(commits []commit) ([]callerChange, error) {
	var out []callerChange
	for _, c := range commits {
		found, ok := b.changes[c.sha]
		if !ok {
			var prs []pullRequest
			if err := b.source.get("/repos/"+source+"/commits/"+c.sha+"/pulls", &prs); err != nil {
				return nil, err
			}
			for _, pr := range prs {
				if pr.MergedAt == "" || pr.Base.Ref != "main" {
					continue
				}
				for _, label := range pr.Labels {
					if label.Name == callerLabel {
						found = append(found, callerChange{pr.Number, pr.HTMLURL, callerSection(pr.Body)})
					}
				}
			}
			b.changes[c.sha] = found
		}
		out = append(out, found...)
	}
	return out, nil
}

// update opens or updates the bump pull request of one repository, and says
// what it did. The result is empty for a repository that does not use the
// shared code.
func (b *bumper) update(c client, repo repository) (string, error) {
	path := "/repos/" + repo.FullName
	var ref struct{ Object struct{ SHA string } }
	err := c.get(path+"/git/ref/heads/"+repo.DefaultBranch, &ref)
	if hasStatus(err, http.StatusNotFound, http.StatusConflict) {
		return "", nil // an empty repository
	}
	if err != nil {
		return "", err
	}
	base := ref.Object.SHA
	files, err := readWorkflows(c, repo.FullName, base)
	if err != nil {
		return "", err
	}
	pins := pinned(files)
	if len(pins) == 0 {
		return "", nil
	}

	oldest := b.target
	for _, pin := range pins {
		if ok, err := b.history.onMain(pin); err != nil {
			return "", err
		} else if !ok {
			return "", fmt.Errorf("it pins %s, which is not on bucketeer's main branch", short(pin))
		}
		older, err := b.history.contains(b.target, pin)
		if err != nil {
			return "", err
		}
		if !older {
			return "already on the newer " + short(pin), nil
		}
		if before, err := b.history.contains(oldest, pin); err != nil {
			return "", err
		} else if before {
			oldest = pin
		}
	}
	commits, err := b.history.shared(oldest, b.target)
	if err != nil {
		return "", err
	}
	if len(commits) == 0 {
		return "up to date", nil
	}
	changes, err := b.callerChanges(commits)
	if err != nil {
		return "", err
	}
	title, body := pullRequestText(oldest, b.target, commits, changes)
	summary := short(oldest) + " to " + short(b.target)
	if len(changes) > 0 {
		summary += ", without auto-merge"
	}

	open, err := bumpPRs(c, repo, "open")
	if err != nil {
		return "", err
	}
	var pr pullRequest
	if len(open) > 0 {
		if err := c.get(fmt.Sprintf("%s/pulls/%d", path, open[0].Number), &pr); err != nil {
			return "", err
		}
	} else if b.automatic {
		closed, err := bumpPRs(c, repo, "closed")
		if err != nil {
			return "", err
		}
		for _, old := range closed {
			if old.MergedAt == "" && old.target() == b.target {
				return fmt.Sprintf("a person closed #%d for this version", old.Number), nil
			}
		}
	}

	tip, own, err := branchState(c, repo)
	if err != nil {
		return "", err
	}
	if pr.Number > 0 {
		current, err := readWorkflows(c, repo.FullName, pr.Head.SHA)
		if err != nil {
			return "", err
		}
		onTarget := pinned(current)
		// Read from the files: a person can edit the text of the pull request.
		for _, pin := range onTarget {
			if older, err := b.history.contains(b.target, pin); err != nil {
				return "", err
			} else if !older {
				return fmt.Sprintf("#%d already moves to the newer %s", pr.Number, short(pin)), nil
			}
		}
		done := len(onTarget) == 1 && onTarget[0] == b.target
		stuck := pr.MergeableState == "dirty" || pr.MergeableState == "behind"
		if done && (!stuck || !own) {
			if b.apply && (pr.Title != title || pr.Body != body) {
				if err := b.describe(c, path, pr, title, body, len(changes) > 0); err != nil {
					return "", err
				}
			}
			return fmt.Sprintf("#%d is already open", pr.Number), nil
		}
	}
	if !own {
		return "", errors.New("the bump branch has commits from a person, so it was left as it is")
	}
	if !b.apply {
		if pr.Number > 0 {
			return fmt.Sprintf("would update #%d: %s", pr.Number, summary), nil
		}
		return "would open a pull request: " + summary, nil
	}

	head, err := b.commit(c, path, base, files, title)
	if err != nil {
		return "", err
	}
	// The text goes first: the push starts security-auto-merge, which reads
	// the marker from it.
	if pr.Number > 0 {
		if err := b.describe(c, path, pr, title, body, true); err != nil {
			return "", err
		}
	}
	if err := moveBranch(c, repo, tip, head); err != nil {
		return "", err
	}
	if pr.Number > 0 {
		return fmt.Sprintf("updated #%d: %s", pr.Number, summary), nil
	}
	err = c.send(http.MethodPost, path+"/pulls", map[string]any{
		"title": title, "body": body, "head": branchName, "base": repo.DefaultBranch,
	}, &pr)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("opened #%d: %s", pr.Number, summary), nil
}

// describe updates the text of an open pull request. An auto-merge that was
// enabled for the version before must not merge the next one unchecked.
func (b *bumper) describe(c client, path string, pr pullRequest, title, body string, stopAutoMerge bool) error {
	if stopAutoMerge && pr.AutoMerge != nil {
		err := c.graphql("mutation($id: ID!) { disablePullRequestAutoMerge(input: {pullRequestId: $id}) { clientMutationId } }",
			map[string]any{"id": pr.NodeID}, nil)
		if err != nil {
			return fmt.Errorf("auto-merge could not be turned off: %w", err)
		}
	}
	return c.send(http.MethodPatch, fmt.Sprintf("%s/pulls/%d", path, pr.Number), map[string]string{"title": title, "body": body}, nil)
}

// noCommit stands for a branch that does not exist.
const noCommit = "0000000000000000000000000000000000000000"

// branchState returns the commit the bump branch is on, and whether every
// commit it adds is the bot's, so it can be replaced.
func branchState(c client, repo repository) (tip string, own bool, err error) {
	path := "/repos/" + repo.FullName
	var ref struct{ Object struct{ SHA string } }
	err = c.get(path+"/git/ref/heads/"+branchName, &ref)
	if hasStatus(err, http.StatusNotFound) {
		return noCommit, true, nil
	}
	if err != nil {
		return "", false, err
	}
	tip = ref.Object.SHA
	var compare struct {
		TotalCommits int `json:"total_commits"`
		Commits      []struct{ Author, Committer struct{ Login string } }
	}
	if err := c.get(path+"/compare/"+repo.DefaultBranch+"..."+tip, &compare); err != nil {
		return "", false, err
	}
	for _, commit := range compare.Commits {
		// A person who amends the bot's commit is only its committer. web-flow
		// is GitHub itself, for a commit made through its API.
		committer := commit.Committer.Login
		if commit.Author.Login != bot || committer != bot && committer != "web-flow" {
			return tip, false, nil
		}
	}
	return tip, len(compare.Commits) == compare.TotalCommits, nil
}

// moveBranch points the bump branch at head, only if it is still on tip, so a
// commit pushed since it was checked is not lost.
func moveBranch(c client, repo repository, tip, head string) error {
	return c.graphql("mutation($input: UpdateRefsInput!) { updateRefs(input: $input) { clientMutationId } }", map[string]any{
		"input": map[string]any{
			"repositoryId": repo.NodeID,
			"refUpdates":   []map[string]any{{"name": "refs/heads/" + branchName, "beforeOid": tip, "afterOid": head, "force": true}},
		},
	}, nil)
}

// commit creates one commit on base with the new SHA. It has no author, so
// GitHub signs it as the app.
func (b *bumper) commit(c client, path, base string, files map[string]file, message string) (string, error) {
	var parent struct{ Tree struct{ SHA string } }
	if err := c.get(path+"/git/commits/"+base, &parent); err != nil {
		return "", err
	}
	var entries []map[string]string
	for name, f := range files {
		content := replaceSHA(f.content, b.target)
		if content == f.content {
			continue
		}
		entries = append(entries, map[string]string{"path": name, "mode": f.mode, "type": "blob", "content": content})
	}
	var tree, created struct{ SHA string }
	err := c.send(http.MethodPost, path+"/git/trees", map[string]any{"base_tree": parent.Tree.SHA, "tree": entries}, &tree)
	if err != nil {
		return "", err
	}
	err = c.send(http.MethodPost, path+"/git/commits", map[string]any{
		"message": message, "tree": tree.SHA, "parents": []string{base},
	}, &created)
	return created.SHA, err
}
