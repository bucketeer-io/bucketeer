package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDailyReport runs report.sh and checks what the daily Slack message
// lists, and that nothing is sent when nobody is needed.
func TestDailyReport(t *testing.T) {
	t.Parallel()
	const (
		newTitle      = "*New vulnerabilities the bot can't fix:*"
		criticalTitle = "*Critical vulnerabilities still open:*"
		stuckTitle    = "*Security fixes not merged after a day:*"
	)
	item := func(name string, isNew, critical bool) finding {
		return finding{Ecosystem: "npm", Package: name, Installed: "1.0.0", Fixed: "2.0.0", Reason: "r", IDs: []string{"CVE-1"}, New: isNew, Critical: critical}
	}
	stuck := `[{"number":5,"title":"bump x","html_url":"https://github.com/o/r/pull/5","created_at":"` +
		time.Now().Add(-48*time.Hour).UTC().Format(time.RFC3339) + `","user":{"login":"bot[bot]"},"body":"Security-Fix: minor"}]`
	for name, test := range map[string]struct {
		open      int
		attention []finding
		prs       string
		want      []string // in this order; empty when no message is sent
		not       []string
	}{
		"nothing":                       {0, nil, "[]", nil, nil},
		"an old high finding":           {8, []finding{item("old-high", false, false)}, "[]", nil, nil},
		"an old critical one":           {8, []finding{item("old-critical", false, true), item("old-high", false, false)}, "[]", []string{criticalTitle, "`old-critical`", "*Open findings:* 8"}, []string{newTitle, "old-high"}},
		"a new critical, once":          {8, []finding{item("new-critical", true, true)}, "[]", []string{newTitle, "`new-critical`", "*Open findings:* 8"}, []string{criticalTitle}},
		"a fix that did not merge":      {8, nil, stuck, []string{stuckTitle, "#5", "*Open findings:* 8"}, []string{newTitle, criticalTitle}},
		"a stuck fix, no findings left": {0, nil, stuck, []string{stuckTitle, "#5", "*Open findings:* 0"}, []string{newTitle, criticalTitle}},
		"all of them": {8, []finding{item("old-critical", false, true), item("new-high", true, false)}, stuck,
			[]string{newTitle, "`new-high`", criticalTitle, "`old-critical`", stuckTitle, "#5", "*Open findings:* 8"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write := func(file, text string) string {
				path := filepath.Join(dir, file)
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				return path
			}
			reportFile := filepath.Join(dir, "report.json")
			if err := writeReport(reportFile, report{OpenFindings: test.open, Attention: test.attention}); err != nil {
				t.Fatal(err)
			}
			command := exec.Command("bash", "../../.github/actions/security-fix/report.sh")
			command.Env = append(os.Environ(), "MODE=daily", "REPORT_FILE="+reportFile, "REPOSITORY=o/r", "BOT_LOGIN=bot[bot]", "BASE_BRANCH=main",
				"SERVER_URL=https://github.com", "OUT_DIR="+dir, "GITHUB_OUTPUT="+filepath.Join(dir, "output"), "OPEN_PRS_FILE="+write("prs.json", test.prs))
			if out, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			output, _ := os.ReadFile(filepath.Join(dir, "output"))
			if sent := strings.Contains(string(output), "daily=true"); sent != (len(test.want) > 0) {
				t.Fatalf("sent is %v", sent)
			}
			if len(test.want) == 0 {
				return
			}
			payload, err := os.ReadFile(filepath.Join(dir, "daily.json"))
			if err != nil {
				t.Fatal(err)
			}
			var message struct {
				Attachments []struct {
					Text string `json:"text"`
				} `json:"attachments"`
			}
			if err := json.Unmarshal(payload, &message); err != nil || len(message.Attachments) != 1 {
				t.Fatalf("%v\n%s", err, payload)
			}
			text := message.Attachments[0].Text
			rest := text
			for _, want := range test.want {
				_, after, ok := strings.Cut(rest, want)
				if !ok {
					t.Fatalf("%q is missing or out of order in:\n%s", want, text)
				}
				rest = after
			}
			for _, not := range test.not {
				if strings.Contains(text, not) {
					t.Errorf("%q should not be in:\n%s", not, text)
				}
			}
		})
	}
}
