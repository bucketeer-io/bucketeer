// Command security-bump moves the repositories that use the shared security
// workflows and actions of this one to a newer commit of them.
//
// It runs from .github/workflows/security-bump.yaml, whose event decides what
// it does: a schedule looks for bump pull requests that are still open after a
// day, anything else opens and updates them. The logs of this repository are
// public, so everything printed goes through a filter that hides the names of
// private repositories. The Slack message, which is not public, has them.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	owner  = "bucketeer-io"
	source = "bucketeer-io/bucketeer"
	bot    = "bucketeer-release-bot[bot]"

	// callerLabel marks a pull request here whose version needs more than a
	// new SHA in the repositories that use it.
	callerLabel = "security-caller-changes"
)

// event is the part of the GitHub event this reads. The inputs are read from
// here and not from the environment, because the log shows the environment of
// each step, and an input can hold the name of a private repository.
type event struct {
	Inputs struct {
		SHA        string `json:"sha"`
		Repository string `json:"repository"`
	} `json:"inputs"`
	WorkflowRun struct {
		ID      int64  `json:"id"`
		HeadSHA string `json:"head_sha"`
	} `json:"workflow_run"`
}

// problem is something a person has to look at.
type problem struct {
	repository, text, url string
}

type runner struct {
	event     event
	eventName string
	history   history
	source    client
	access    access
	apply     bool
	mask      bool // hide the private names in the rest of the job too
	out       io.Writer
	hide      *strings.Replacer
}

func (r *runner) printf(format string, args ...any) {
	fmt.Fprintln(r.out, r.hide.Replace(strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", " ")))
}

func main() {
	apply := flag.Bool("apply", false, "open and update the pull requests")
	root := flag.String("root", ".", "checkout of bucketeer with its full history")
	slack := flag.String("slack", "", "write the Slack message, if one is needed, to this file")
	flag.Parse()

	r := &runner{
		eventName: os.Getenv("GITHUB_EVENT_NAME"),
		history:   history{dir: *root, main: "refs/remotes/origin/main"},
		apply:     *apply,
		mask:      os.Getenv("GITHUB_ACTIONS") == "true",
		out:       os.Stdout,
		hide:      strings.NewReplacer(),
	}
	problems, err := r.start()
	if err != nil {
		r.printf("::error::%s", err)
	}
	if len(problems) > 0 && *slack != "" {
		if writeErr := os.WriteFile(*slack, slackMessage(problems, runURL()), 0o600); writeErr != nil {
			r.printf("::error::%s", writeErr)
			err = writeErr
		}
	}
	if err != nil {
		os.Exit(1)
	}
}

func runURL() string {
	return fmt.Sprintf("https://github.com/%s/actions/runs/%s", source, os.Getenv("GITHUB_RUN_ID"))
}

func (r *runner) start() ([]problem, error) {
	const url = "https://api.github.com"
	if path := os.Getenv("GITHUB_EVENT_PATH"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &r.event); err != nil {
			return nil, err
		}
	}
	r.source = client{url, os.Getenv("GH_TOKEN")}
	if id := os.Getenv("APP_CLIENT_ID"); id != "" {
		a, err := newApp(url, id, os.Getenv("APP_PRIVATE_KEY"))
		if err != nil {
			return nil, err
		}
		r.access = a
	} else if r.apply {
		return nil, errors.New("APP_CLIENT_ID is required with -apply")
	} else {
		r.access = person{url, os.Getenv("GH_TOKEN")}
	}
	return r.run()
}

func (r *runner) run() ([]problem, error) {
	if r.eventName == "schedule" {
		repos, err := r.targets()
		if err != nil {
			return nil, err
		}
		return r.findOpen(repos, time.Now())
	}
	target, err := r.targetSHA()
	if err != nil {
		return nil, err
	}
	tested, err := r.tested(target)
	if err != nil {
		return nil, err
	}
	if !tested {
		text := "security-scan and security-fix have not both succeeded with the shared code of " + short(target)
		switch {
		case !r.apply:
			r.printf("::warning::%s", text)
		case r.eventName == "workflow_run":
			// Not an error: a failed scan or fix has its own Slack message,
			// and its next success starts this again.
			r.printf("::notice::%s", text)
			return nil, nil
		default:
			return nil, errors.New(text)
		}
	}
	repos, err := r.targets()
	if err != nil {
		return nil, err
	}
	return r.bump(repos, target)
}

// targetSHA is the commit to move to: the one a person asked for, or the last
// one that changed the shared code.
func (r *runner) targetSHA() (string, error) {
	sha := r.event.Inputs.SHA
	chosen := sha != ""
	if !chosen {
		sha = r.event.WorkflowRun.HeadSHA
	}
	if sha == "" {
		var err error
		if sha, err = r.history.head(); err != nil {
			return "", err
		}
	}
	if !commitSHA.MatchString(sha) {
		return "", errors.New("the SHA must be a full 40-character commit SHA")
	}
	if ok, err := r.history.onMain(sha); err != nil {
		return "", err
	} else if !ok {
		return "", errors.New("the SHA is not on the main branch")
	}
	if chosen {
		return sha, nil
	}
	return r.history.lastShared(sha)
}

// tested tells whether security-scan and security-fix both succeeded on main
// with the shared code of sha. They may have run on a later commit, as long as
// it did not change the shared code: the fixer runs on the newest commit when
// its scan ends, and a newer scan cancels an older one.
func (r *runner) tested(sha string) (bool, error) {
	want, err := r.history.lastShared(sha)
	if err != nil {
		return false, err
	}
	for _, workflow := range []string{"security-scan.yaml", "security-fix.yaml"} {
		var reply struct {
			Runs []struct {
				ID      int64  `json:"id"`
				Event   string `json:"event"`
				HeadSHA string `json:"head_sha"`
			} `json:"workflow_runs"`
		}
		if err := r.source.get("/repos/"+source+"/actions/workflows/"+workflow+"/runs?branch=main&status=success&per_page=100", &reply); err != nil {
			return false, err
		}
		// The list can be a moment behind the run that started this one.
		if workflow == "security-fix.yaml" && r.eventName == "workflow_run" {
			if last, err := r.history.lastShared(r.event.WorkflowRun.HeadSHA); err == nil && last == want {
				if ran, err := r.fixerRan(r.event.WorkflowRun.ID); err != nil {
					return false, err
				} else if ran {
					continue
				}
			}
		}
		found := false
		for _, run := range reply.Runs {
			// A pull request from a fork can have a branch called main, and a
			// fixer started by hand can be a dry run.
			if run.Event == "pull_request" || workflow == "security-fix.yaml" && run.Event != "workflow_run" {
				continue
			}
			if ok, err := r.history.onMain(run.HeadSHA); err != nil {
				return false, err
			} else if !ok {
				continue
			}
			if last, err := r.history.lastShared(run.HeadSHA); err != nil || last != want {
				continue
			}
			if workflow == "security-fix.yaml" {
				if ran, err := r.fixerRan(run.ID); err != nil {
					return false, err
				} else if !ran {
					continue
				}
			}
			found = true
			break
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// fixerRan tells whether the job that runs the fixer succeeded in a run of
// security-fix. The result of the run alone does not say that it was not
// skipped.
func (r *runner) fixerRan(id int64) (bool, error) {
	var reply struct {
		Jobs []struct{ Name, Conclusion string }
	}
	if err := r.source.get(fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?per_page=100", source, id), &reply); err != nil {
		return false, err
	}
	for _, job := range reply.Jobs {
		if job.Name == "open-prs" {
			return job.Conclusion == "success", nil
		}
	}
	return false, nil
}

// targets lists the repositories to look at, and hides the names of the
// private ones from here on.
func (r *runner) targets() ([]repository, error) {
	all, err := r.access.repositories()
	if err != nil {
		return nil, err
	}
	// Longest first, so a name that starts with another one is hidden whole.
	sort.Slice(all, func(i, j int) bool { return len(all[i].Name) > len(all[j].Name) })
	var full, bare []string
	var repos []repository
	for _, repo := range all {
		if repo.Private {
			full = append(full, repo.FullName, "a private repository")
			bare = append(bare, repo.Name, "a private repository")
			// The runner does not show the value. This covers what the filter
			// cannot, such as the Slack action, which logs the message when
			// debug logging is on.
			if r.mask {
				fmt.Fprintln(r.out, "::add-mask::"+repo.Name)
			}
		}
		if repo.Archived || repo.FullName == source {
			continue
		}
		repos = append(repos, repo)
	}
	r.hide = strings.NewReplacer(append(full, bare...)...)
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	only := strings.TrimPrefix(r.event.Inputs.Repository, owner+"/")
	if only == "" {
		return repos, nil
	}
	for _, repo := range repos {
		if repo.Name == only {
			return []repository{repo}, nil
		}
	}
	// The name is not printed: it may be a private repository.
	return nil, errors.New("the app is not installed on the requested repository, or it is archived")
}

// bump updates every repository. One that fails does not stop the others.
func (r *runner) bump(repos []repository, target string) ([]problem, error) {
	b := &bumper{
		history: r.history, source: r.source, target: target, apply: r.apply,
		automatic: r.eventName == "workflow_run", changes: map[string][]callerChange{},
	}
	permissions := map[string]string{"contents": "read", "pull_requests": "read"}
	if r.apply {
		permissions = map[string]string{"contents": "write", "pull_requests": "write", "workflows": "write"}
	}
	var problems []problem
	for _, repo := range repos {
		c, err := r.access.client(repo, permissions)
		result := ""
		if err == nil {
			result, err = b.update(c, repo)
		}
		if err != nil {
			r.printf("::error::%s: %s", repo.Name, err)
			problems = append(problems, problem{repo.FullName, "could not be updated to " + short(target) + ": " + err.Error(), ""})
			continue
		}
		if result != "" {
			r.printf("%s: %s", repo.Name, result)
		}
	}
	return problems, failed(problems, "could not be updated")
}

// findOpen reports the bump pull requests that did not merge within a day.
func (r *runner) findOpen(repos []repository, now time.Time) ([]problem, error) {
	var problems, unread []problem
	for _, repo := range repos {
		c, err := r.access.client(repo, map[string]string{"pull_requests": "read"})
		var prs []pullRequest
		if err == nil {
			prs, err = bumpPRs(c, repo, "open")
		}
		if err != nil {
			r.printf("::error::%s: %s", repo.Name, err)
			unread = append(unread, problem{repo.FullName, "its bump pull request could not be checked: " + err.Error(), ""})
			continue
		}
		for _, pr := range prs {
			created, err := time.Parse(time.RFC3339, pr.CreatedAt)
			if err == nil && now.Sub(created) < 24*time.Hour {
				continue
			}
			r.printf("%s: #%d is still open", repo.Name, pr.Number)
			text := "still open after a day; check its CI, then merge or close it"
			if strings.HasPrefix(pr.Body, manualMarker) {
				text = "needs changes in the repository's workflows; its text says which"
			}
			problems = append(problems, problem{repo.FullName, text, pr.HTMLURL})
		}
	}
	return append(problems, unread...), failed(unread, "could not be checked")
}

func failed(problems []problem, what string) error {
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("%d repositories %s", len(problems), what)
}

// slackMessage has the same form as the ones of the security-fix action.
func slackMessage(problems []problem, run string) []byte {
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	var text strings.Builder
	for i, p := range problems {
		line := "• " + escape.Replace(p.repository) + ": " + escape.Replace(p.text)
		if p.url != "" {
			line += " (<" + p.url + "|pull request>)"
		}
		// Slack shows at most 3,000 characters in one section.
		if i == 20 || text.Len()+len(line) > 2800 {
			fmt.Fprintf(&text, "…and %d more\n", len(problems)-i)
			break
		}
		text.WriteString(line + "\n")
	}
	data, _ := json.Marshal(map[string]any{
		"text": "<!here>",
		"attachments": []map[string]any{{
			"title":      source + ": bumps of the security actions need attention",
			"title_link": run,
			"color":      "danger",
			"mrkdwn_in":  []string{"text"},
			"text":       strings.TrimSpace(text.String()),
		}},
	})
	return data
}
