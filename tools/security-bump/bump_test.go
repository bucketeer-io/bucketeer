package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// testHistory is a bucketeer checkout with these commits on main, and one
// more, "branch", that is not on it.
//
//	v1     changes the action
//	v2     changes tools/security-fix
//	test   changes only a test of tools/security-fix
//	other  changes something else
//	v3     changes the shared workflow
func testHistory(t *testing.T) (history, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	shas := map[string]string{}
	add := func(name, path, subject string) {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", ".")
		git("commit", "-q", "-m", subject)
		shas[name] = git("rev-parse", "HEAD")
	}
	add("v1", ".github/actions/security-fix/action.yml", "ci: one (#1)")
	add("v2", "tools/security-fix/main.go", "ci: two `x` @someone (#2)")
	add("test", "tools/security-fix/main_test.go", "test: only a test")
	add("other", "pkg/a.go", "feat: other")
	add("v3", ".github/workflows/security-scan-shared.yaml", "ci: three (#3)")
	git("checkout", "-q", "-b", "side")
	add("branch", "tools/security-fix/main.go", "ci: not merged")
	return history{dir, "main"}, shas
}

func TestReplaceSHA(t *testing.T) {
	t.Parallel()
	old, new := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for name, test := range map[string]struct{ in, want string }{
		"action":        {"uses: bucketeer-io/bucketeer/.github/actions/security-fix@" + old, "uses: bucketeer-io/bucketeer/.github/actions/security-fix@" + new},
		"workflow":      {"uses: bucketeer-io/bucketeer/.github/workflows/x.yaml@" + old + " # note", "uses: bucketeer-io/bucketeer/.github/workflows/x.yaml@" + new + " # note"},
		"quoted, crlf":  {"uses: \"bucketeer-io/bucketeer/.github/actions/a@" + old + "\"\r\n", "uses: \"bucketeer-io/bucketeer/.github/actions/a@" + new + "\"\r\n"},
		"other action":  {"uses: actions/checkout@" + old, "uses: actions/checkout@" + old},
		"other repo":    {"uses: bucketeer-io/bucketeer-docs/.github/actions/a@" + old, "uses: bucketeer-io/bucketeer-docs/.github/actions/a@" + old},
		"other owner":   {"uses: not-bucketeer-io/bucketeer/.github/actions/a@" + old, "uses: not-bucketeer-io/bucketeer/.github/actions/a@" + old},
		"tag":           {"uses: bucketeer-io/bucketeer/.github/actions/a@v1", "uses: bucketeer-io/bucketeer/.github/actions/a@v1"},
		"SHA elsewhere": {"ref: " + old, "ref: " + old},
		"longer hex":    {"bucketeer-io/bucketeer/.github/actions/a@" + old + "a", "bucketeer-io/bucketeer/.github/actions/a@" + old + "a"},
	} {
		if got := replaceSHA(test.in, new); got != test.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestHistory(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	for from, want := range map[string]string{"v1": "v1", "v2": "v2", "test": "v2", "other": "v2", "v3": "v3"} {
		if got, err := h.lastShared(sha[from]); err != nil || got != sha[want] {
			t.Errorf("lastShared(%s) = %s, %v; want %s", from, got, err, want)
		}
	}
	commits, err := h.shared(sha["v1"], sha["v3"])
	if err != nil || len(commits) != 2 || commits[0].sha != sha["v3"] || commits[1].sha != sha["v2"] {
		t.Errorf("shared(v1, v3) = %v, %v", commits, err)
	}
	for _, test := range []struct {
		sha  string
		want bool
	}{{sha["v1"], true}, {sha["branch"], false}, {strings.Repeat("0", 40), false}} {
		if got, err := h.onMain(test.sha); err != nil || got != test.want {
			t.Errorf("onMain(%s) = %t, %v", test.sha, got, err)
		}
	}
}

func TestTargetSHA(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	run := func(input, workflowRun string) (string, error) {
		r := &runner{history: h}
		r.event.Inputs.SHA, r.event.WorkflowRun.HeadSHA = input, workflowRun
		return r.targetSHA()
	}
	if got, err := run("", ""); err != nil || got != sha["v3"] {
		t.Errorf("default: %s, %v", got, err)
	}
	if got, err := run("", sha["other"]); err != nil || got != sha["v2"] {
		t.Errorf("workflow run: %s, %v", got, err)
	}
	if got, err := run(sha["other"], ""); err != nil || got != sha["other"] {
		t.Errorf("input: %s, %v", got, err)
	}
	for _, bad := range []string{sha["v1"][:9], "main", strings.ToUpper(sha["v1"]) + " ", sha["branch"], sha["v1"] + "\n"} {
		if got, err := run(bad, ""); err == nil {
			t.Errorf("%q was accepted as %s", bad, got)
		}
	}
}

func TestCallerSection(t *testing.T) {
	t.Parallel()
	body := "## Summary\r\nx\r\n\r\n## Caller changes\r\n\r\nAdd `actions: read`.\r\n### Where\r\nThe fix jobs.\r\n\r\n## Test plan\r\ny"
	if got := callerSection(body); got != "Add `actions: read`.\n### Where\nThe fix jobs." {
		t.Errorf("got %q", got)
	}
	if got := callerSection("## Summary\nx"); got != "" {
		t.Errorf("got %q", got)
	}
}

// fakeRepo is one repository of fakeGitHub.
type fakeRepo struct {
	repository
	files     map[string]string // of the default branch
	branch    map[string]string // of the bump branch, nil when there is none
	author    string            // of the commit on the bump branch
	committer string
	prs       []map[string]any
	broken    bool
	mergeable string
}

// fakeGitHub answers the API calls the tool makes, and keeps what it writes.
type fakeGitHub struct {
	t       *testing.T
	repos   []*fakeRepo
	labels  map[string]string // commit: body of its labelled pull request
	runs    map[string][]map[string]any
	writes  []string
	bodies  map[string]map[string]any
	skipped bool // the fixer job was skipped in every run
	minted  []map[string]any
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	missing := func() { w.WriteHeader(404); reply(map[string]string{"message": "Not Found"}) }
	data, _ := io.ReadAll(req.Body)
	var in map[string]any
	_ = json.Unmarshal(data, &in)
	path := req.URL.Path

	switch {
	case path == "/orgs/bucketeer-io/installation":
		reply(map[string]any{"id": 7})
		return
	case path == "/app/installations/7/access_tokens":
		f.minted = append(f.minted, in)
		reply(map[string]string{"token": "t"})
		return
	case path == "/installation/repositories":
		var repos []repository
		for _, r := range f.repos {
			repos = append(repos, r.repository)
		}
		reply(map[string]any{"repositories": repos})
		return
	case strings.HasPrefix(path, "/repos/bucketeer-io/bucketeer/actions/workflows/"):
		reply(map[string]any{"workflow_runs": f.runs[strings.Split(path, "/")[6]]})
		return
	case path == "/repos/bucketeer-io/bucketeer/actions/runs/42/jobs":
		conclusion := "success"
		if f.skipped {
			conclusion = "skipped"
		}
		reply(map[string]any{"jobs": []map[string]string{{"name": "report", "conclusion": "success"}, {"name": "open-prs", "conclusion": conclusion}}})
		return
	case strings.HasPrefix(path, "/repos/bucketeer-io/bucketeer/commits/"):
		prs := []map[string]any{}
		if body, ok := f.labels[strings.Split(path, "/")[5]]; ok {
			prs = append(prs, map[string]any{"number": 3210, "html_url": "https://github.com/bucketeer-io/bucketeer/pull/3210", "body": body,
				"merged_at": "2026-12-01T00:00:00Z", "base": map[string]string{"ref": "main"}, "labels": []map[string]string{{"name": callerLabel}}})
		}
		reply(prs)
		return
	case path == "/graphql":
		variables := in["variables"].(map[string]any)
		if input, ok := variables["input"].(map[string]any); ok {
			update := input["refUpdates"].([]any)[0].(map[string]any)
			if update["name"] != "refs/heads/"+branchName || update["afterOid"] != "new" {
				f.t.Errorf("ref update: %v", update)
			}
			f.writes = append(f.writes, fmt.Sprintf("%s: move %s", input["repositoryId"], update["beforeOid"]))
			reply(map[string]any{"data": nil})
			return
		}
		if id, ok := variables["id"]; ok {
			f.writes = append(f.writes, "disable auto-merge "+id.(string))
			reply(map[string]any{"data": nil})
			return
		}
		for _, r := range f.repos {
			if r.Name != variables["name"] {
				continue
			}
			if r.broken {
				reply(map[string]any{"errors": []map[string]string{{"message": "Something broke in bucketeer-io/" + r.Name}}})
				return
			}
			files := r.files
			if strings.HasPrefix(variables["path"].(string), "branch-head:") {
				files = r.branch
			}
			entries := []map[string]any{}
			for name, text := range files {
				entries = append(entries, map[string]any{"name": name, "mode": 0o100644, "object": map[string]any{"text": text}})
			}
			reply(map[string]any{"data": map[string]any{"repository": map[string]any{"object": map[string]any{"entries": entries}}}})
		}
		return
	}

	parts := strings.SplitN(path, "/", 5) // "", repos, owner, name, rest
	var r *fakeRepo
	for _, candidate := range f.repos {
		if candidate.Name == parts[3] {
			r = candidate
		}
	}
	if r == nil {
		f.t.Errorf("unexpected call: %s %s", req.Method, path)
		missing()
		return
	}
	call := req.Method + " " + parts[4]
	if req.Method != http.MethodGet {
		f.writes = append(f.writes, r.Name+": "+call)
		f.bodies[r.Name+": "+call] = in
	}
	switch {
	case call == "GET git/ref/heads/main":
		reply(map[string]any{"object": map[string]string{"sha": "base-head"}})
	case call == "GET git/ref/heads/"+branchName:
		if r.branch == nil {
			missing()
			return
		}
		reply(map[string]any{"object": map[string]string{"sha": "branch-head"}})
	case call == "GET compare/main...branch-head":
		reply(map[string]any{"total_commits": 1, "commits": []any{map[string]any{"author": map[string]string{"login": r.author}, "committer": map[string]string{"login": r.committer}}}})
	case call == "GET pulls":
		out := []map[string]any{}
		for _, pr := range r.prs {
			if pr["state"] == req.URL.Query().Get("state") {
				out = append(out, pr)
			}
		}
		reply(out)
	case strings.HasPrefix(call, "GET pulls/"):
		pr := r.prs[0]
		pr["mergeable_state"] = r.mergeable
		reply(pr)
	case strings.HasPrefix(call, "GET git/commits/"):
		reply(map[string]any{"tree": map[string]string{"sha": "base-tree"}})
	case call == "POST git/trees", call == "POST git/commits", call == "POST pulls",
		strings.HasPrefix(call, "PATCH "):
		reply(map[string]any{"sha": "new", "number": 9})
	default:
		f.t.Errorf("unexpected call: %s", call)
		missing()
	}
}

func uses(sha string) string {
	return "# keep\njobs:\n  a:\n    uses: bucketeer-io/bucketeer/.github/actions/security-fix@" + sha + "\n    other: actions/checkout@" + strings.Repeat("c", 40)
}

func newRepo(name string, files map[string]string) *fakeRepo {
	return &fakeRepo{repository: repository{Name: name, FullName: owner + "/" + name, DefaultBranch: "main", NodeID: name}, files: files, author: bot, committer: bot}
}

func openPR(sha, marker string) map[string]any {
	return map[string]any{"number": 5, "state": "open", "body": marker + sha + "\n\ntext", "node_id": "N", "auto_merge": map[string]any{},
		"user": map[string]string{"login": bot}, "head": map[string]string{"sha": "branch-head"},
		"created_at": "2026-12-20T00:00:00Z", "html_url": "https://github.com/o/r/pull/5"}
}

var testKey = sync.OnceValue(func() string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
})

// run runs the tool against f for the target, and returns what it printed.
func run(t *testing.T, f *fakeGitHub, h history, eventName, input string, apply bool) (string, []problem, error) {
	t.Helper()
	f.t, f.bodies, f.writes = t, map[string]map[string]any{}, nil
	server := httptest.NewServer(f)
	defer server.Close()
	a, err := newApp(server.URL, "client", testKey())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := &runner{eventName: eventName, history: h, source: client{server.URL, "t"}, access: a, apply: apply, out: &out, hide: strings.NewReplacer()}
	if eventName == "workflow_run" {
		r.event.WorkflowRun.ID, r.event.WorkflowRun.HeadSHA = 42, input
	} else {
		r.event.Inputs.SHA = input
	}
	problems, err := r.run()
	return out.String(), problems, err
}

func testedRuns(sha string) map[string][]map[string]any {
	return map[string][]map[string]any{
		"security-scan.yaml": {{"event": "push", "head_sha": sha}},
		"security-fix.yaml":  {{"id": 42, "event": "workflow_run", "head_sha": sha}},
	}
}

func TestUpdate(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	files := func(name string) map[string]string { return map[string]string{"security-fix.yaml": uses(sha[name])} }
	for name, test := range map[string]struct {
		repo   func(*fakeRepo)
		event  string // workflow_run unless set
		target string // v3 unless set
		labels map[string]string
		want   string
		writes []string
	}{
		"opens a pull request": {
			want:   "opened #9: " + short(sha["v1"]) + " to " + short(sha["v3"]),
			writes: []string{"POST git/trees", "POST git/commits", "move 0000000000000000000000000000000000000000", "POST pulls"},
		},
		"already on the version": {repo: func(r *fakeRepo) { r.files = files("v3") }, want: "up to date"},
		"no change of the shared code in between": {
			repo: func(r *fakeRepo) { r.files = files("v2") }, event: "workflow_dispatch", target: "other", want: "up to date"},
		"never older": {repo: func(r *fakeRepo) { r.files = files("v3") }, event: "workflow_dispatch", target: "v2", want: "already on the newer"},
		"one of its files is newer": {repo: func(r *fakeRepo) {
			r.files = map[string]string{"a.yaml": uses(sha["v1"]), "b.yaml": uses(sha["v3"])}
		}, event: "workflow_dispatch", target: "v2", want: "already on the newer"},
		"not on main":         {repo: func(r *fakeRepo) { r.files = files("branch") }, want: "not on bucketeer's main"},
		"does not use it":     {repo: func(r *fakeRepo) { r.files = map[string]string{"ci.yaml": "uses: actions/checkout@v4"} }, want: ""},
		"not a workflow file": {repo: func(r *fakeRepo) { r.files = map[string]string{"notes.md": uses(sha["v1"])} }, want: ""},
		"updates the open pull request": {
			repo: func(r *fakeRepo) {
				r.branch, r.prs = files("v2"), []map[string]any{openPR(sha["v2"], autoMarker)}
			},
			want:   "updated #5",
			writes: []string{"POST git/trees", "POST git/commits", "disable auto-merge N", "PATCH pulls/5", "move branch-head"},
		},
		"rebuilds a conflicting one": {
			repo: func(r *fakeRepo) {
				r.branch, r.prs, r.mergeable = files("v3"), []map[string]any{openPR(sha["v3"], autoMarker)}, "dirty"
			},
			want:   "updated #5",
			writes: []string{"POST git/trees", "POST git/commits", "disable auto-merge N", "PATCH pulls/5", "move branch-head"},
		},
		"does not push the same version again": {
			repo: func(r *fakeRepo) {
				r.branch, r.prs = files("v3"), []map[string]any{openPR(sha["v3"], autoMarker)}
			},
			want: "#5 is already open", writes: []string{"PATCH pulls/5"}, // only its text differs
		},
		"does not move an open one back": {
			repo: func(r *fakeRepo) {
				r.branch, r.prs = files("v3"), []map[string]any{openPR(sha["v3"], autoMarker)}
			},
			event: "workflow_dispatch", target: "v2", want: "#5 already moves to the newer",
		},
		"does not move an open one back when its text was edited": {
			repo: func(r *fakeRepo) {
				r.branch, r.prs = files("v3"), []map[string]any{openPR("", "edited")}
			},
			event: "workflow_dispatch", target: "v2", want: "#5 already moves to the newer",
		},
		"keeps the commits of a person": {
			repo: func(r *fakeRepo) {
				r.branch, r.author, r.prs = files("v2"), "someone", []map[string]any{openPR(sha["v2"], manualMarker)}
			},
			want: "commits from a person",
		},
		"keeps a commit a person amended": {
			repo: func(r *fakeRepo) {
				r.branch, r.committer, r.prs = files("v2"), "someone", []map[string]any{openPR(sha["v2"], manualMarker)}
			},
			want: "commits from a person",
		},
		"does not open a closed one again": {
			repo: func(r *fakeRepo) {
				pr := openPR(sha["v3"], autoMarker)
				pr["state"] = "closed"
				r.prs = []map[string]any{pr}
			},
			want: "a person closed #5",
		},
		"opens a closed one again when asked": {
			repo: func(r *fakeRepo) {
				pr := openPR(sha["v3"], autoMarker)
				pr["state"] = "closed"
				r.prs = []map[string]any{pr}
			},
			event: "workflow_dispatch", want: "opened #9",
			writes: []string{"POST git/trees", "POST git/commits", "move 0000000000000000000000000000000000000000", "POST pulls"},
		},
		"a label on an earlier version still counts": {
			labels: map[string]string{sha["v2"]: "## Caller changes\nAdd actions: read."},
			want:   "without auto-merge",
			writes: []string{"POST git/trees", "POST git/commits", "move 0000000000000000000000000000000000000000", "POST pulls"},
		},
		"a label on a version it already has does not": {
			repo:   func(r *fakeRepo) { r.files = files("v2") },
			labels: map[string]string{sha["v2"]: "## Caller changes\nAdd actions: read."},
			want:   "to " + short(sha["v3"]) + "\n",
			writes: []string{"POST git/trees", "POST git/commits", "move 0000000000000000000000000000000000000000", "POST pulls"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			event, target := test.event, test.target
			if event == "" {
				event = "workflow_run"
			}
			if target == "" {
				target = "v3"
			}
			repo := newRepo("sdk", files("v1"))
			if test.repo != nil {
				test.repo(repo)
			}
			f := &fakeGitHub{repos: []*fakeRepo{repo}, labels: test.labels, runs: testedRuns(sha[target])}
			out, _, _ := run(t, f, h, event, sha[target], true)
			if !strings.Contains(out, test.want) || test.want == "" && out != "" {
				t.Errorf("printed %q, want %q", out, test.want)
			}
			var writes []string
			for _, write := range f.writes {
				writes = append(writes, strings.TrimPrefix(write, "sdk: "))
			}
			if !reflect.DeepEqual(writes, test.writes) {
				t.Errorf("wrote %q, want %q", writes, test.writes)
			}
			// The same run without -apply writes nothing.
			if _, _, err := run(t, f, h, event, sha[target], false); len(f.writes) > 0 {
				t.Errorf("the dry run wrote %q (%v)", f.writes, err)
			}
			for _, request := range f.minted {
				if permissions := request["permissions"].(map[string]any); request["repositories"] == nil && !reflect.DeepEqual(permissions, map[string]any{"metadata": "read"}) {
					t.Errorf("a token for every repository can do %v", permissions)
				}
			}
		})
	}
}

func TestPullRequest(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	f := &fakeGitHub{repos: []*fakeRepo{newRepo("sdk", map[string]string{"a.yaml": uses(sha["v1"]), "b.yml": "name: b"})}, runs: testedRuns(sha["v3"])}
	if _, _, err := run(t, f, h, "workflow_run", sha["v3"], true); err != nil {
		t.Fatal(err)
	}
	title := "ci: bump the bucketeer security actions to " + short(sha["v3"])
	tree := f.bodies["sdk: POST git/trees"]["tree"].([]any)
	if len(tree) != 1 {
		t.Fatalf("changes %d files", len(tree))
	}
	if entry := tree[0].(map[string]any); entry["path"] != ".github/workflows/a.yaml" || entry["content"] != uses(sha["v3"]) || entry["mode"] != "100644" {
		t.Errorf("tree entry: %v", entry)
	}
	if got := f.bodies["sdk: POST git/commits"]["message"]; got != title {
		t.Errorf("commit message: %s", got)
	}
	pr := f.bodies["sdk: POST pulls"]
	body := pr["body"].(string)
	if pr["title"] != title || pr["head"] != branchName || pr["base"] != "main" {
		t.Errorf("pull request: %v", pr)
	}
	for _, want := range []string{
		"https://github.com/bucketeer-io/bucketeer/compare/" + sha["v1"] + "..." + sha["v3"],
		"`ci: two 'x' @someone (#2)`", "`ci: three (#3)`",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the body lacks %q:\n%s", want, body)
		}
	}
	if !strings.HasPrefix(body, "Security-Bump: "+sha["v3"]+"\n") || strings.Contains(body, "only a test") || strings.Contains(body, "Security-Fix") {
		t.Errorf("body:\n%s", body)
	}

	f.labels = map[string]string{sha["v2"]: "## Caller changes\n~~~\n@someone fixes #1\n~~~"}
	if _, _, err := run(t, f, h, "workflow_run", sha["v3"], true); err != nil {
		t.Fatal(err)
	}
	body = f.bodies["sdk: POST pulls"]["body"].(string)
	if !strings.HasPrefix(body, "Security-Bump-Manual: ") || !strings.Contains(body, "~~~~text\n~~~\n@someone fixes #1\n~~~\n~~~~\n") {
		t.Errorf("body:\n%s", body)
	}
}

func TestFanOut(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	files := map[string]string{"a.yaml": uses(sha["v1"])}
	private, archived, broken, itself := newRepo("secret-site", files), newRepo("old", files), newRepo("secret", files), newRepo("bucketeer", files)
	private.Private, archived.Archived, broken.Private, broken.broken = true, true, true, true
	f := &fakeGitHub{repos: []*fakeRepo{broken, archived, itself, newRepo("sdk", files), private}, runs: testedRuns(sha["v3"])}

	out, problems, err := run(t, f, h, "workflow_run", sha["v3"], true)
	if err == nil {
		t.Error("the run did not fail")
	}
	if strings.Contains(out, "secret") || !strings.Contains(out, "a private repository: opened") || !strings.Contains(out, "sdk: opened") {
		t.Errorf("printed:\n%s", out)
	}
	if strings.Count(out, "opened") != 2 {
		t.Errorf("an archived repository or bucketeer itself was updated:\n%s", out)
	}
	if len(problems) != 1 || problems[0].repository != "bucketeer-io/secret" {
		t.Errorf("problems: %v", problems)
	}
	var message map[string]any
	if err := json.Unmarshal(slackMessage(problems, "https://example.com"), &message); err != nil || message["text"] != "<!here>" {
		t.Errorf("Slack message: %v, %v", message, err)
	}
	for _, request := range f.minted {
		if repos, ok := request["repositories"].([]any); ok && len(repos) != 1 {
			t.Errorf("a token is for %v", repos)
		}
	}
}

func TestTested(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	for name, test := range map[string]struct {
		runs map[string][]map[string]any
		want bool
	}{
		"both":                      {testedRuns(sha["v2"]), true},
		"on a later, equal version": {testedRuns(sha["other"]), true},
		"on the version before":     {testedRuns(sha["v1"]), false},
		"on a newer version":        {testedRuns(sha["v3"]), false},
		"no scan":                   {map[string][]map[string]any{"security-fix.yaml": {{"event": "workflow_run", "head_sha": sha["v2"]}}}, false},
		"no fix":                    {map[string][]map[string]any{"security-scan.yaml": {{"event": "push", "head_sha": sha["v2"]}}}, false},
		"only the tests of a pull request": {map[string][]map[string]any{
			"security-scan.yaml": {{"event": "push", "head_sha": sha["v2"]}}, "security-fix.yaml": {{"event": "pull_request", "head_sha": sha["v2"]}}}, false},
	} {
		f := &fakeGitHub{repos: []*fakeRepo{newRepo("sdk", map[string]string{"a.yaml": uses(sha["v1"])})}, runs: test.runs}
		_, _, err := run(t, f, h, "workflow_dispatch", sha["v2"], true)
		if (err == nil) != test.want || (len(f.writes) > 0) != test.want {
			t.Errorf("%s: err %v, writes %v", name, err, f.writes)
		}
	}
}

func TestSkippedFixer(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	for _, eventName := range []string{"workflow_run", "workflow_dispatch"} {
		f := &fakeGitHub{repos: []*fakeRepo{newRepo("sdk", map[string]string{"a.yaml": uses(sha["v1"])})}, runs: testedRuns(sha["v3"]), skipped: true}
		out, _, _ := run(t, f, h, eventName, sha["v3"], true)
		if len(f.writes) > 0 || !strings.Contains(out, "have not both succeeded") && eventName == "workflow_run" {
			t.Errorf("%s: wrote %v, printed %q", eventName, f.writes, out)
		}
	}
}

func TestFindOpen(t *testing.T) {
	t.Parallel()
	h, sha := testHistory(t)
	old, recent, person := newRepo("old", nil), newRepo("recent", nil), newRepo("person", nil)
	old.prs = []map[string]any{openPR(sha["v3"], manualMarker)}
	fresh := openPR(sha["v3"], autoMarker)
	fresh["created_at"] = time.Now().Add(-time.Hour).Format(time.RFC3339)
	recent.prs = []map[string]any{fresh}
	other := openPR(sha["v3"], autoMarker)
	other["user"] = map[string]string{"login": "someone"}
	person.prs = []map[string]any{other}
	f := &fakeGitHub{repos: []*fakeRepo{old, recent, person}}
	_, problems, err := run(t, f, h, "schedule", "", true)
	if err != nil || len(problems) != 1 || problems[0].repository != "bucketeer-io/old" || !strings.Contains(problems[0].text, "needs changes") {
		t.Errorf("problems: %v, %v", problems, err)
	}
	if len(f.writes) > 0 {
		t.Errorf("wrote %v", f.writes)
	}
}

func TestSlackMessageLimit(t *testing.T) {
	t.Parallel()
	var problems []problem
	for i := range 40 {
		problems = append(problems, problem{fmt.Sprintf("o/r%d", i), strings.Repeat("<", 100), ""})
	}
	var message struct{ Attachments []struct{ Text string } }
	if err := json.Unmarshal(slackMessage(problems, ""), &message); err != nil {
		t.Fatal(err)
	}
	if text := message.Attachments[0].Text; len(text) > 3000 || !strings.Contains(text, "more") {
		t.Errorf("%d characters: %s", len(text), text)
	}
}
