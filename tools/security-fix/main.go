package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// baseBranch is the branch that is scanned and that pull requests target.
var baseBranch = "main"

var baseBranchName = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// foundBy is the line in each pull request that links the scan run that
// found the issue and where all open findings are.
var foundBy string

var runURL = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+/actions/runs/\d+$`)

func main() {
	apply := flag.Bool("apply", false, "open the pull requests")
	max := flag.Int("max-prs", maxPRs, "maximum pull requests opened in one run")
	rootFlag := flag.String("root", "", "repository to fix (default: the repository of the current directory)")
	reportPath := flag.String("report", "", "write the findings that need a person, as JSON, to this file")
	newWithin := flag.Duration("new-within", 24*time.Hour, "a finding first seen within this long is reported as new")
	flag.Parse()

	root, err := gitText(*rootFlag, "rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	root = strings.TrimSpace(root)
	if branch := os.Getenv("BASE_BRANCH"); branch != "" {
		if !baseBranchName.MatchString(branch) {
			fmt.Fprintf(os.Stderr, "unexpected BASE_BRANCH %q\n", branch)
			os.Exit(1)
		}
		baseBranch = branch
	}
	repo := os.Getenv("GITHUB_REPOSITORY")
	if repo == "" {
		repo = "bucketeer-io/bucketeer"
	}
	foundBy = "All open findings are in the [Security tab](https://github.com/" + repo + "/security/code-scanning)."
	if scan := os.Getenv("SCAN_RUN_URL"); runURL.MatchString(scan) {
		foundBy = "Found by [this security scan run](" + scan + "). " + foundBy
	}
	prToken := os.Getenv("GH_TOKEN")
	alertToken := os.Getenv("ALERT_TOKEN")
	if alertToken == "" {
		alertToken = prToken
	}
	if *apply && prToken == "" {
		fmt.Fprintln(os.Stderr, "GH_TOKEN is not set")
		os.Exit(1)
	}
	// The commit author is passed in so the developer's git config is never
	// used and the workflow decides which app the commits belong to.
	author := commitAuthor{name: os.Getenv("BOT_NAME"), email: os.Getenv("BOT_EMAIL")}
	if *apply && (author.name == "" || author.email == "") {
		fmt.Fprintln(os.Stderr, "BOT_NAME and BOT_EMAIL are required with -apply")
		os.Exit(1)
	}

	// Open pull requests are read before the base branch is fetched. A pull
	// request that merges in between is then either still in this list, which
	// reserves its image tag, or already on the fetched branch, whose tag the
	// next bump starts from. Reading them the other way round can miss both.
	prs, err := openPRTexts(repo, prToken)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	prs = onBase(trustedPRs(prs, repo, trustedAuthors(author.name)), baseBranch)
	own := ownFixes(prs, author.name)
	if *apply {
		if err := run(root, nil, "git", "fetch", "--depth=1", "origin", "+refs/heads/"+baseBranch+":refs/remotes/origin/"+baseBranch); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := resetWorktree(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	var alerts []codeAlert
	var scanURL string
	if os.Getenv("PRIVATE_REPOSITORY") == "true" {
		get := func(path string) ([]byte, error) { return ghJSON(alertToken, "api", path) }
		alerts, scanURL, err = loadScanAlerts(get, repo, os.Getenv("SCAN_RUN_ID"), time.Now())
		foundBy = "Found by [this security scan run](" + scanURL + "). All open findings are in its " + scanArtifact + " artifact."
	} else {
		alerts, err = loadAlerts(repo, alertToken)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	planned, openAlerts, notes, found, err := collect(root, alerts, time.Now(), *newWithin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	found.ScanURL = scanURL
	if *reportPath != "" {
		if err := writeReport(*reportPath, found); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	for _, note := range notes {
		fmt.Println(note)
	}
	claimed := map[string]bool{}
	floors := map[string]version{}
	claim := func(item bump) {
		claimImages(claimed, item.images)
		for directory, tag := range item.imageTags {
			claimed[directory] = true
			if floors[directory].less(tag) {
				floors[directory] = tag
			}
		}
	}
	// The bot's own fixes are checked against the plan without them, so a fix
	// still waiting for a helper image tag counts as needed.
	needed, _ := groupBumps(planned, withoutPRs(prs, own))
	needed = withImages(root, needed)
	refreshed := refreshOwn(root, repo, author, prs, own, needed, openAlerts, *apply, floors, claim)
	failures := refreshed.failures
	if *apply {
		if err := resetWorktree(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	// Planned after the cleanup, so the pull requests closed above no longer
	// count as open fixes. Fixes a planned fix replaces are left out too, but
	// they stay open, and their image tags reserved for that fix, until it
	// opens.
	prs = withoutPRs(prs, refreshed.closed)
	reservedFor := map[string]string{}
	var replaced []pullRequest
	for key, predecessors := range refreshed.predecessors {
		held, _ := imagesHeld(predecessors)
		for image := range held {
			reservedFor[image] = key
		}
		replaced = append(replaced, predecessors...)
	}
	planning := withoutPRs(prs, replaced)
	bumps, skipped := groupBumps(planned, planning)
	bumps, waiting := releaseImageTags(root, bumps, planning)
	bumps = replacementsFirst(bumps, refreshed.predecessors)
	for _, note := range append(skipped, waiting...) {
		fmt.Println(note)
	}
	if len(bumps) == 0 {
		fmt.Println("nothing to open")
		exitOnFailures(failures)
		return
	}
	if !*apply {
		plan, extra := takeImagePlan(bumps, *max, reservedFor)
		for _, note := range extra {
			fmt.Println(note)
		}
		if len(plan) == 0 {
			fmt.Println("nothing to open")
			return
		}
		for _, item := range plan {
			fmt.Printf("would open %s %s\n", item.action, item.title())
			for _, pr := range refreshed.predecessors[item.key()] {
				closeFix(repo, pr, false, "replaced by "+item.title())
			}
		}
		return
	}
	opened := 0
	for _, item := range bumps {
		if opened >= *max {
			fmt.Printf("skip %s %s: the run limit is %d\n", item.name, item.target, *max)
			continue
		}
		// Claimed only after a pull request is opened. A rejected bump leaves
		// the tag free, and the next bump for that image is tried in this run.
		conflict := imageConflict(item, claimed)
		if conflict == "" {
			conflict = reservedConflict(item, reservedFor)
		}
		if conflict != "" {
			fmt.Printf("skip %s %s: the %s image tag already has an open bump\n", item.name, item.target, conflict)
			continue
		}
		didOpen, err := publish(root, repo, author, &item, floors)
		if err != nil {
			failures++
			fmt.Printf("failed %s: %s\n", item.branch(), err)
			if resetErr := resetWorktree(root); resetErr != nil {
				fmt.Printf("could not reset the worktree: %s\n", resetErr)
			}
			continue
		}
		if !didOpen {
			continue
		}
		claim(item)
		opened++
		// Closed only now that the replacement is open. One that fails to
		// close is retried next run, against the replacement's header.
		for _, pr := range refreshed.predecessors[item.key()] {
			if !closeFix(repo, pr, true, "replaced by "+item.title()) {
				failures++
			}
		}
	}
	exitOnFailures(failures)
}

func exitOnFailures(failures int) {
	if failures > 0 {
		fmt.Fprintf(os.Stderr, "%d pull request(s) failed\n", failures)
		os.Exit(1)
	}
}

// collect takes the open alerts and plans the version each finding needs,
// before open pull requests are taken into account. It also returns the ids
// of every open alert.
func collect(root string, alerts []codeAlert, now time.Time, newWithin time.Duration) ([]raw, map[string]bool, []string, report, error) {
	ignored := map[string]bool{}
	if text, err := os.ReadFile(filepath.Join(root, ".trivyignore")); err == nil {
		for _, id := range ignoreID.FindAllString(string(text), -1) {
			ignored[id] = true
		}
	}
	versions := readGoMods(root)
	advisories := map[string]osvAdvisory{}
	var raws []raw
	var notes []string
	var found report
	openAlerts := openAlertIDs(alerts)
	for _, alert := range alerts {
		tool := strings.ToLower(alert.Tool.Name)
		message := alert.MostRecentInstance.Message.Text
		path := alert.MostRecentInstance.Location.Path
		vulnID := alert.Rule.ID
		// Trivy high and critical findings are uploaded with result level error.
		// A reachable govulncheck finding is selected from its call-stack
		// sentence, the same gate as result.level == "error" in the daily scan.
		if tool == "trivy" && alert.Rule.Severity != "error" {
			continue
		}
		var fixes []raw
		var note string
		switch tool {
		case "trivy":
			fixes, note = rawsFromTrivy(message, path, vulnID, versions, root, ignored)
		case "govulncheck":
			if !govulncheckReachable(message) {
				if vulnID == "" {
					vulnID = "govulncheck"
				}
				notes = append(notes, "skip "+vulnID+": the vulnerable function is not called")
				continue
			}
			if !goVulnID.MatchString(vulnID) {
				label := vulnID
				if label == "" {
					label = "govulncheck"
				}
				note = attentionPrefix + label + ": unexpected advisory id"
				break
			}
			advisory, ok := advisories[vulnID]
			if !ok {
				var err error
				advisory, err = loadOSV(vulnID)
				if err != nil {
					return nil, nil, nil, found, err
				}
				advisories[vulnID] = advisory
			}
			fixes, note = rawsFromGovulncheck(message, path, vulnID, advisory, versions, ignored)
		default:
			continue
		}
		raws = append(raws, fixes...)
		item, attention := attentionFinding(alert, note, now, newWithin)
		if len(fixes) > 0 || attention {
			found.OpenFindings++
		}
		if attention {
			found.add(item)
			continue
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	return consolidate(raws), openAlerts, notes, found, nil
}

// openAlertIDs returns the ids of the open alerts that a fix of the bot can
// still close. A Trivy alert on a file the bot does not update, such as the
// lockfile of another package manager, stays open whatever the bot merges.
// Counting it would keep a fix open after the base branch has it, when the
// same advisory is reported for both files.
func openAlertIDs(alerts []codeAlert) map[string]bool {
	ids := map[string]bool{}
	for _, alert := range alerts {
		if alert.Rule.ID == "" {
			continue
		}
		if strings.EqualFold(alert.Tool.Name, "trivy") && !botUpdates(alert.MostRecentInstance.Location.Path) {
			continue
		}
		ids[alert.Rule.ID] = true
	}
	return ids
}

// botUpdates tells whether a Trivy alert on path is one rawsFromTrivy plans
// a fix for: a go.mod, a yarn lockfile or a pnpm lockfile.
func botUpdates(path string) bool {
	return strings.HasSuffix(path, "go.mod") || strings.HasSuffix(path, "yarn.lock") || filepath.Base(path) == pnpmLockName
}

// report is what the Slack messages are built from: how many findings are
// open, and which of them the bot cannot fix. ScanURL is the scan run they
// come from in a private repository, which has no Security tab to link.
type report struct {
	OpenFindings int       `json:"open_findings"`
	Attention    []finding `json:"attention"`
	ScanURL      string    `json:"scan_url,omitempty"`
}

// finding is one or more alerts for the same package and reason that need a
// person. New means one of them first appeared within the -new-within window,
// and Critical that Trivy rates one of them critical.
type finding struct {
	Ecosystem string   `json:"ecosystem"`
	Package   string   `json:"package"`
	Installed string   `json:"installed"`
	Fixed     string   `json:"fixed"`
	Reason    string   `json:"reason"`
	IDs       []string `json:"ids"`
	URL       string   `json:"url"`
	New       bool     `json:"new"`
	Critical  bool     `json:"critical"`
}

func (r *report) add(item finding) {
	for i := range r.Attention {
		existing := &r.Attention[i]
		if existing.Ecosystem == item.Ecosystem && existing.Package == item.Package &&
			existing.Installed == item.Installed && existing.Fixed == item.Fixed && existing.Reason == item.Reason {
			for _, id := range item.IDs {
				if !containsString(existing.IDs, id) {
					existing.IDs = append(existing.IDs, id)
				}
			}
			existing.New = existing.New || item.New
			existing.Critical = existing.Critical || item.Critical
			return
		}
	}
	r.Attention = append(r.Attention, item)
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// trivyCritical matches the severity line of a Trivy message. The severity of
// the rule cannot tell critical from high: both are "error".
var trivyCritical = regexp.MustCompile(`(?m)^Severity: CRITICAL\s*$`)

// attentionFinding turns a "needs a person" note into a finding for Slack.
func attentionFinding(alert codeAlert, note string, now time.Time, newWithin time.Duration) (finding, bool) {
	if !strings.HasPrefix(note, attentionPrefix) {
		return finding{}, false
	}
	reason := strings.TrimPrefix(note, attentionPrefix)
	if _, after, ok := strings.Cut(reason, ": "); ok {
		reason = after
	}
	item := finding{
		Ecosystem: alertEcosystem(alert.MostRecentInstance.Location.Path),
		Reason:    reason,
		IDs:       []string{},
		URL:       alert.HTMLURL,
	}
	if alert.Rule.ID != "" {
		item.IDs = []string{alert.Rule.ID}
	}
	if strings.EqualFold(alert.Tool.Name, "trivy") {
		item.Critical = trivyCritical.MatchString(alert.MostRecentInstance.Message.Text)
		if pkg, installed, fixed, ok := parseTrivy(alert.MostRecentInstance.Message.Text); ok {
			item.Package, item.Installed, item.Fixed = pkg, installed, fixed
			if pkg == "stdlib" || pkg == "std" {
				item.Ecosystem, item.Package = "Go", "go"
			}
		}
	}
	if created, err := time.Parse(time.RFC3339, alert.CreatedAt); err == nil {
		item.New = now.Sub(created) <= newWithin
	}
	return item, true
}

func alertEcosystem(path string) string {
	switch filepath.Base(path) {
	case "go.mod", "go.sum":
		return "Go module"
	case "yarn.lock", "package-lock.json", "pnpm-lock.yaml", "package.json":
		return "npm"
	default:
		return "other"
	}
}

func writeReport(path string, found report) error {
	if found.Attention == nil {
		found.Attention = []finding{}
	}
	data, err := json.Marshal(found)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

type codeAlert struct {
	HTMLURL   string `json:"html_url"`
	CreatedAt string `json:"created_at"`
	Rule      struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
	} `json:"rule"`
	Tool struct {
		Name string `json:"name"`
	} `json:"tool"`
	MostRecentInstance struct {
		Message struct {
			Text string `json:"text"`
		} `json:"message"`
		Location struct {
			Path string `json:"path"`
		} `json:"location"`
	} `json:"most_recent_instance"`
}

func loadAlerts(repo, token string) ([]codeAlert, error) {
	payload, err := ghJSON(token, "api", "--paginate", "--slurp", "repos/"+repo+"/code-scanning/alerts?state=open&ref=refs/heads/"+baseBranch+"&per_page=100")
	if err != nil {
		return nil, err
	}
	return flattenAlerts(payload)
}

func flattenAlerts(payload []byte) ([]codeAlert, error) {
	payload = bytes.TrimSpace(payload)
	if bytes.Equal(payload, []byte("[]")) || bytes.Equal(payload, []byte("null")) {
		return nil, nil
	}
	if bytes.HasPrefix(payload, []byte("[[")) {
		var pages [][]codeAlert
		if err := json.Unmarshal(payload, &pages); err != nil {
			return nil, err
		}
		var flat []codeAlert
		for _, page := range pages {
			flat = append(flat, page...)
		}
		return flat, nil
	}
	var alerts []codeAlert
	if err := json.Unmarshal(payload, &alerts); err != nil {
		return nil, fmt.Errorf("unexpected alert payload: %w", err)
	}
	return alerts, nil
}

func loadOSV(vulnID string) (osvAdvisory, error) {
	if !goVulnID.MatchString(vulnID) {
		return osvAdvisory{}, fmt.Errorf("refusing to fetch advisory %s", vulnID)
	}
	response, err := http.Get("https://api.osv.dev/v1/vulns/" + vulnID)
	if err != nil {
		return osvAdvisory{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return osvAdvisory{}, err
	}
	if response.StatusCode != http.StatusOK {
		return osvAdvisory{}, fmt.Errorf("advisory %s: %s", vulnID, response.Status)
	}
	var advisory osvAdvisory
	if err := json.Unmarshal(body, &advisory); err != nil {
		return osvAdvisory{}, err
	}
	return advisory, nil
}

type pullRequest struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	HeadRefName string `json:"headRefName"`
	HeadSHA     string `json:"headSha"`
	BaseRefName string `json:"baseRefName"`
	Author      string `json:"author"`
	HeadRepo    string `json:"headRepo"`
}

func trustedAuthors(botName string) map[string]bool {
	authors := map[string]bool{"dependabot[bot]": true}
	if botName != "" {
		authors[botName] = true
	}
	return authors
}

// trustedPRs keeps the pull requests that may stand in for a fix or reserve
// an image tag. Anyone can open a pull request whose text names a dependency
// bump or an Image line, so only Dependabot and this bot count, and only from
// a branch in this repository.
func trustedPRs(prs []pullRequest, repo string, authors map[string]bool) []pullRequest {
	var out []pullRequest
	for _, pr := range prs {
		if authors[pr.Author] && strings.EqualFold(pr.HeadRepo, repo) {
			out = append(out, pr)
		}
	}
	return out
}

func openPRTexts(repo, token string) ([]pullRequest, error) {
	// Paginate every open pull request. A fixed limit of 100 hides an older
	// pull request, and the branch it uses can then be deleted as an orphan.
	payload, err := ghJSON(token, "api", "--paginate", "--slurp", "repos/"+repo+"/pulls?state=open&per_page=100")
	if err != nil {
		return nil, err
	}
	listed, err := decodePages[apiPull](payload)
	if err != nil {
		return nil, fmt.Errorf("unexpected pull request payload: %w", err)
	}
	prs := make([]pullRequest, 0, len(listed))
	for _, item := range listed {
		prs = append(prs, pullRequest{
			Number: item.Number, Title: item.Title, Body: jsonString(item.Body),
			HeadRefName: item.Head.Ref, HeadSHA: item.Head.SHA, BaseRefName: item.Base.Ref,
			Author: item.User.Login, HeadRepo: item.Head.Repo.FullName,
		})
	}
	return prs, nil
}

type apiPull struct {
	Number int             `json:"number"`
	Title  string          `json:"title"`
	Body   json.RawMessage `json:"body"`
	User   struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func jsonString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return ""
	}
	return text
}

func decodePages[T any](payload []byte) ([]T, error) {
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || bytes.Equal(payload, []byte("[]")) || bytes.Equal(payload, []byte("null")) {
		return nil, nil
	}
	if bytes.HasPrefix(payload, []byte("[[")) {
		var pages [][]T
		if err := json.Unmarshal(payload, &pages); err != nil {
			return nil, err
		}
		var flat []T
		for _, page := range pages {
			flat = append(flat, page...)
		}
		return flat, nil
	}
	var items []T
	if err := json.Unmarshal(payload, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func branchHasOpenPR(repo, branch string) (bool, error) {
	owner, _, ok := strings.Cut(repo, "/")
	if !ok {
		return false, fmt.Errorf("unexpected repository %s", repo)
	}
	payload, err := ghJSON("", "api", "repos/"+repo+"/pulls?state=open&per_page=1&head="+url.QueryEscape(owner+":"+branch))
	if err != nil {
		return false, err
	}
	var pulls []struct {
		Number int `json:"number"`
	}
	if err := json.Unmarshal(payload, &pulls); err != nil {
		return false, err
	}
	return len(pulls) > 0, nil
}

func ghJSON(token string, args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	if token == "" {
		cmd.Env = os.Environ()
	} else {
		env := make([]string, 0, len(os.Environ())+1)
		for _, item := range os.Environ() {
			if !strings.HasPrefix(item, "GH_TOKEN=") {
				env = append(env, item)
			}
		}
		cmd.Env = append(env, "GH_TOKEN="+token)
	}
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("%s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	return out, nil
}

type commitAuthor struct {
	name, email string
}

func publish(root, repo string, author commitAuthor, item *bump, floors map[string]version) (bool, error) {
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
		fmt.Printf("no file changes for %s %s\n", item.name, item.target)
		return false, nil
	}
	if err := run(root, nil, "git", "checkout", "-b", item.branch()); err != nil {
		return false, err
	}
	if err := run(root, nil, "git", "-c", "user.name="+author.name, "-c", "user.email="+author.email, "commit", "-am", item.title()); err != nil {
		return false, err
	}
	// A previous run can leave the branch behind when the push works and the
	// pull request does not. Replace that branch so this push is a fast-forward
	// of nothing: the branch is deleted first, then created again. A branch
	// that still has an open pull request is left alone.
	if err := deleteOrphanBranch(root, repo, item.branch()); err != nil {
		return false, err
	}
	if err := run(root, nil, "git", "push", "--set-upstream", "origin", item.branch()); err != nil {
		return false, err
	}
	if err := run(root, nil, "gh", "pr", "create", "--repo", repo, "--base", baseBranch, "--head", item.branch(), "--title", item.title(), "--body", item.body()); err != nil {
		if delErr := deleteOrphanBranch(root, repo, item.branch()); delErr != nil {
			return false, fmt.Errorf("%w; deleting %s: %v", err, item.branch(), delErr)
		}
		return false, err
	}
	fmt.Println("opened", item.branch())
	return true, nil
}

func applyBump(root string, item *bump, floors map[string]version) error {
	switch item.ecosystem {
	case "stdlib":
		return applyStdlib(root, item, floors)
	case "go":
		if !modulePath.MatchString(item.name) {
			return fmt.Errorf("refusing to run go get for %s", item.name)
		}
		return applyModule(root, item, floors)
	case "yarn":
		if !npmName.MatchString(item.name) {
			return fmt.Errorf("refusing to run yarn upgrade for %s", item.name)
		}
		return applyYarn(root, *item)
	case "pnpm":
		if !npmName.MatchString(item.name) {
			return fmt.Errorf("refusing to run pnpm update for %s", item.name)
		}
		return applyPnpm(root, *item)
	default:
		return fmt.Errorf("unknown ecosystem %s", item.ecosystem)
	}
}

func applyStdlib(root string, item *bump, floors map[string]version) error {
	changed := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "go.mod" {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || skippedPath(rel) {
			return nil
		}
		text, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		changedFile, writeErr := writeIfChanged(path, updateGoMod(string(text), item.target))
		if writeErr != nil {
			return writeErr
		}
		if changedFile {
			changed[moduleDir(rel)] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	var dockerfiles []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "Dockerfile" {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || skippedPath(rel) {
			return nil
		}
		dockerfiles = append(dockerfiles, path)
		return nil
	})
	devcontainer := filepath.Join(root, ".github", ".devcontainer", "Dockerfile")
	if _, err := os.Stat(devcontainer); err == nil {
		dockerfiles = append(dockerfiles, devcontainer)
	}
	var changedDocker []string
	for _, path := range dockerfiles {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		changedFile, err := writeIfChanged(path, updateGoImages(string(text), item.target))
		if err != nil {
			return err
		}
		if changedFile {
			changedDocker = append(changedDocker, path)
		}
	}
	for _, path := range changedDocker {
		makefile := filepath.Join(filepath.Dir(path), "Makefile")
		text, err := os.ReadFile(makefile)
		if err != nil {
			continue
		}
		directory := moduleDir(relPath(root, makefile))
		updated := nextImageTag(string(text), floors[directory])
		changedFile, err := writeIfChanged(makefile, updated)
		if err != nil {
			return err
		}
		if changedFile {
			if tag, ok := tagValue(updated); ok {
				if item.imageTags == nil {
					item.imageTags = map[string]version{}
				}
				item.imageTags[directory] = tag
			}
		}
	}
	env := append(os.Environ(), "GOTOOLCHAIN=auto")
	dirs := sortedKeys(changed)
	for _, directory := range dirs {
		if err := tidyWithoutRaisingGo(modulePathJoin(root, directory), env); err != nil {
			return err
		}
	}
	return buildReadonly(root, dirs)
}

func applyModule(root string, item *bump, floors map[string]version) error {
	env := append(os.Environ(), "GOTOOLCHAIN=auto")
	changed := map[string]bool{}
	for _, directory := range directoriesToUpgrade(readGoMods(root)[item.name], item.directories, item.target) {
		cwd := modulePathJoin(root, directory)
		// go get can raise the go line before tidy runs, so the comparison
		// has to start from the file as it was before either command.
		before, err := os.ReadFile(filepath.Join(cwd, "go.mod"))
		if err != nil {
			return err
		}
		if err := run(cwd, env, "go", "get", item.name+"@v"+item.target.String()); err != nil {
			return err
		}
		if err := run(cwd, env, "go", "mod", "tidy"); err != nil {
			return err
		}
		if err := rejectRaisedGo(cwd, before); err != nil {
			return err
		}
		changed[directory] = true
	}
	dirs := sortedKeys(changed)
	if err := bumpImageTags(root, dirs, floors, item); err != nil {
		return err
	}
	return buildReadonly(root, dirs)
}

func tidyWithoutRaisingGo(dir string, env []string) error {
	modPath := filepath.Join(dir, "go.mod")
	before, err := os.ReadFile(modPath)
	if err != nil {
		return err
	}
	if err := run(dir, env, "go", "mod", "tidy"); err != nil {
		return err
	}
	return rejectRaisedGo(dir, before)
}

func rejectRaisedGo(dir string, before []byte) error {
	after, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return err
	}
	// GOTOOLCHAIN=auto will fetch the next Go minor when a dependency asks
	// for it. The Dockerfiles would still build with the previous minor, so
	// the pull request is not opened.
	if raisedGoMinor(string(before), string(after)) {
		return fmt.Errorf("%s: the upgrade raises the Go minor", dir)
	}
	return nil
}

func directoriesToUpgrade(installed map[string]version, planned []string, target version) []string {
	allowed := map[string]bool{}
	for _, directory := range planned {
		allowed[directory] = true
	}
	var out []string
	for directory, current := range installed {
		if allowed[directory] && current.less(target) {
			out = append(out, directory)
		}
	}
	sort.Strings(out)
	return out
}

func bumpImageTags(root string, directories []string, floors map[string]version, item *bump) error {
	for _, directory := range directories {
		makefile := filepath.Join(modulePathJoin(root, directory), "Makefile")
		text, err := os.ReadFile(makefile)
		if err != nil {
			continue
		}
		updated := nextImageTag(string(text), floors[directory])
		if _, err := writeIfChanged(makefile, updated); err != nil {
			return err
		}
		if tag, ok := tagValue(updated); ok {
			if item.imageTags == nil {
				item.imageTags = map[string]version{}
			}
			item.imageTags[directory] = tag
		}
	}
	return nil
}

func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

func tagValue(text string) (version, bool) {
	match := tagRE.FindStringSubmatch(text)
	if match == nil {
		return version{}, false
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return version{major, minor, patch}, true
}

func buildReadonly(root string, directories []string) error {
	env := append(os.Environ(), "GOTOOLCHAIN=auto", "GOFLAGS=-mod=readonly")
	for _, directory := range directories {
		if err := run(modulePathJoin(root, directory), env, "go", "build", "./..."); err != nil {
			return err
		}
	}
	return nil
}

func applyYarn(root string, item bump) error {
	// Yarn runs dependency lifecycle scripts. Those scripts must not see the
	// release app token or the alert token, and --ignore-scripts keeps them
	// from running at all. Git still uses the credentials stored for the push.
	env := dependencyEnv()
	for _, directory := range item.directories {
		cwd := modulePathJoin(root, directory)
		lockPath := filepath.Join(cwd, "yarn.lock")
		manifestPath := filepath.Join(cwd, "package.json")
		lock, err := os.ReadFile(lockPath)
		if err != nil {
			return err
		}
		manifestText, err := os.ReadFile(manifestPath)
		if err != nil {
			return err
		}
		if berryLock(string(lock)) {
			if err := applyBerry(root, directory, item); err != nil {
				return err
			}
			continue
		}
		var manifest map[string]any
		if err := json.Unmarshal(manifestText, &manifest); err != nil {
			return err
		}
		direct, resolutions, moved, err := planYarnUpdate(string(lock), manifest, item.name, item.target, item.action)
		if err != nil {
			return err
		}
		// yarn upgrade moves the direct spec but not a resolution that holds
		// the old copy. That copy then stays in the lockfile, and a later
		// install keeps it. The spec and the resolutions are changed
		// together instead, before one install.
		pinned := false
		if direct {
			var updated string
			updated, pinned, err = pinDirectWithResolution(string(manifestText), string(lock), item.name, item.target, resolutions, moved)
			if err != nil {
				return err
			}
			if pinned {
				if err := os.WriteFile(manifestPath, []byte(updated), 0o644); err != nil {
					return err
				}
				if err := run(cwd, env, "yarn", "install", "--ignore-scripts", "--ignore-engines"); err != nil {
					return err
				}
			}
		}
		if direct && !pinned {
			spec := item.name + "@" + item.target.String()
			if err := run(cwd, env, "yarn", "upgrade", spec, "--ignore-scripts", "--ignore-engines"); err != nil {
				return err
			}
		}
		if len(resolutions) > 0 && !pinned {
			// yarn upgrade may have rewritten package.json. Fold the pins
			// into whatever is on disk now, including a broad resolution
			// that would otherwise hide them.
			current, err := os.ReadFile(manifestPath)
			if err != nil {
				return err
			}
			existing, _, _, _, findErr := findResolutions(string(current))
			if findErr != nil {
				return findErr
			}
			pins := mergeResolutionPins(existing, resolutions, string(lock), item.name, item.target, moved)
			updated, err := upsertResolutions(string(current), pins)
			if err != nil {
				return err
			}
			if err := os.WriteFile(manifestPath, []byte(updated), 0o644); err != nil {
				return err
			}
			if err := run(cwd, env, "yarn", "install", "--ignore-scripts", "--ignore-engines"); err != nil {
				return err
			}
		}
		if err := run(cwd, env, "yarn", "install", "--frozen-lockfile", "--ignore-scripts", "--ignore-engines"); err != nil {
			return err
		}
		updatedLock, err := os.ReadFile(lockPath)
		if err != nil {
			return err
		}
		if err := verifyYarnEdges(string(lock), string(updatedLock), item.name, item.target, moved); err != nil {
			return err
		}
	}
	return nil
}

// dependencyEnv is the environment of yarn and pnpm: without the tokens, so
// dependency scripts never see them.
func dependencyEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch key {
		case "GH_TOKEN", "ALERT_TOKEN", "GITHUB_TOKEN":
			continue
		}
		env = append(env, item)
	}
	return env
}

func moduleDir(rel string) string {
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." {
		return "."
	}
	return dir
}

func modulePathJoin(root, directory string) string {
	if directory == "." {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(directory))
}

func skippedPath(rel string) bool {
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "vendor" || part == "node_modules" {
			return true
		}
	}
	return false
}

func writeIfChanged(path, updated string) (bool, error) {
	current, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if string(current) == updated {
		return false, nil
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func deleteOrphanBranch(root, repo, branch string) error {
	open, err := branchHasOpenPR(repo, branch)
	if err != nil {
		return err
	}
	if open {
		return fmt.Errorf("refusing to delete %s: an open pull request uses it", branch)
	}
	return deleteRemoteBranchIfPresent(root, branch)
}

func deleteRemoteBranchIfPresent(root, branch string) error {
	exists, err := remoteBranchExists(root, branch)
	if err != nil || !exists {
		return err
	}
	return run(root, nil, "git", "push", "origin", "--delete", branch)
}

func remoteBranchExists(root, branch string) (bool, error) {
	cmd := exec.Command("git", "ls-remote", "--exit-code", "--heads", "origin", branch)
	cmd.Dir = root
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 2 {
		return false, nil
	}
	return false, err
}

func resetWorktree(root string) error {
	if err := run(root, nil, "git", "checkout", "--force", baseBranch); err != nil {
		return err
	}
	if err := run(root, nil, "git", "reset", "--hard", "origin/"+baseBranch); err != nil {
		return err
	}
	return run(root, nil, "git", "clean", "-fd")
}

func run(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func gitText(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = "git " + strings.Join(args, " ") + " failed"
		}
		return "", fmt.Errorf("%s", msg)
	}
	return stdout.String(), nil
}
