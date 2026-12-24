package main

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// sharedCode is what the other repositories load from this one, as git
// pathspecs. The push paths in security-scan.yaml list the same files, so a
// change to any of them is scanned and fixed with before it is fanned out.
var sharedCode = []string{
	".github/workflows/security-scan-shared.yaml",
	".github/actions/security-fix",
	".github/actions/security-notify",
	".github/actions/security-auto-merge",
	"tools/security-fix",
	":(exclude,glob)**/*_test.go",
}

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

type commit struct {
	sha, subject string
}

// history reads the commits of the bucketeer checkout in dir.
type history struct {
	dir, main string
}

func (h history) git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = h.dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// contains tells whether ancestor is part of the history of sha. A commit
// that the checkout does not have is not part of any history on main.
func (h history) contains(sha, ancestor string) (bool, error) {
	if !commitSHA.MatchString(sha) || !commitSHA.MatchString(ancestor) {
		return false, errors.New("not a full commit SHA")
	}
	for _, id := range []string{sha, ancestor} {
		if _, err := h.git("cat-file", "-e", id+"^{commit}"); err != nil {
			return false, nil
		}
	}
	_, err := h.git("merge-base", "--is-ancestor", ancestor, sha)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func (h history) head() (string, error) {
	return h.git("rev-parse", "--verify", h.main+"^{commit}")
}

func (h history) onMain(sha string) (bool, error) {
	head, err := h.head()
	if err != nil {
		return false, err
	}
	return h.contains(head, sha)
}

// lastShared is the last commit up to sha that changed the shared code. Two
// commits with the same one hold the same shared code.
func (h history) lastShared(sha string) (string, error) {
	out, err := h.git(append([]string{"log", "-1", "--format=%H", sha, "--"}, sharedCode...)...)
	if err == nil && out == "" {
		err = fmt.Errorf("no commit up to %s changed the shared code", short(sha))
	}
	return out, err
}

// shared lists the commits after old, up to new, that changed the shared
// code, newest first.
func (h history) shared(old, new string) ([]commit, error) {
	out, err := h.git(append([]string{"log", "--format=%H %s", old + ".." + new, "--"}, sharedCode...)...)
	if err != nil || out == "" {
		return nil, err
	}
	var commits []commit
	for _, line := range strings.Split(out, "\n") {
		sha, subject, _ := strings.Cut(line, " ")
		commits = append(commits, commit{sha, subject})
	}
	return commits, nil
}

func short(sha string) string {
	if len(sha) > 9 {
		return sha[:9]
	}
	return sha
}
