package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

const emptySARIF = `{"runs":[{"tool":{"driver":{"name":"osv-scanner"}},"results":[]}]}`

// trivySARIF has one result, with the level only on the rule, per package.
func trivySARIF(packages ...string) string {
	var results []string
	for _, pkg := range packages {
		results = append(results, fmt.Sprintf(`{"ruleId":"CVE-1","message":{"text":"Package: %s\nInstalled Version: 1.0.0\nFixed Version: 2.0.0\n"},
			"locations":[{"physicalLocation":{"artifactLocation":{"uri":"my%%20app/yarn.lock"}}}]}`, pkg))
	}
	return `{"runs":[{"tool":{"driver":{"name":"Trivy","rules":[{"id":"CVE-1","defaultConfiguration":{"level":"error"}}]}},"results":[` + strings.Join(results, ",") + `]}]}`
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for name, text := range files {
		file, err := archive.Create("sarif-part/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func scanZip(t *testing.T, packages ...string) []byte {
	return zipOf(t, map[string]string{"trivy.sarif": trivySARIF(packages...), "osv-scanner.sarif": emptySARIF})
}

func TestAlertsFromSARIF(t *testing.T) {
	alerts, err := alertsFromSARIF([]byte(trivySARIF("a")))
	if err != nil || len(alerts) != 1 {
		t.Fatalf("%v %v", alerts, err)
	}
	alert := alerts[0]
	pkg, installed, fixed, ok := parseTrivy(alert.MostRecentInstance.Message.Text)
	if alert.Tool.Name != "Trivy" || alert.Rule.ID != "CVE-1" || alert.Rule.Severity != "error" ||
		alert.MostRecentInstance.Location.Path != "my app/yarn.lock" || !ok || pkg != "a" || installed != "1.0.0" || fixed != "2.0.0" {
		t.Fatalf("%+v", alert)
	}

	result := `{"runs":[{"tool":{"driver":{"name":"x","rules":[{"id":"R","defaultConfiguration":{"level":"note"}}]}},"results":[{"ruleId":%q,"level":%q,"locations":[{}]}]}]}`
	for _, c := range []struct{ name, rule, level, want string }{
		{"the result wins over the rule", "R", "error", "error"},
		{"the default of the rule", "R", "", "note"},
		{"the SARIF default", "other", "", "warning"},
	} {
		alerts, err := alertsFromSARIF([]byte(fmt.Sprintf(result, c.rule, c.level)))
		if err != nil || len(alerts) != 1 || alerts[0].Rule.Severity != c.want {
			t.Errorf("%s: %+v %v", c.name, alerts, err)
		}
	}

	for name, text := range map[string]string{
		"empty file":  "",
		"cut off":     trivySARIF("a")[:80],
		"no runs":     `{}`,
		"no tool":     `{"runs":[{"results":[]}]}`,
		"no location": `{"runs":[{"tool":{"driver":{"name":"x"}},"results":[{"ruleId":"R"}]}]}`,
	} {
		if _, err := alertsFromSARIF([]byte(text)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// fakeScans serves the scan runs 1 (oldest) to 4 on the second page of the
// workflow's runs, after a page of cancelled ones. Run 3 is a push scan, the
// others are scheduled, and conclusion is the one of run 4.
func fakeScans(t *testing.T, artifacts map[int][]byte, expired int, conclusion string) apiGet {
	run := func(id int, conclusion string) string {
		return fmt.Sprintf(`{"id":%d,"workflow_id":7,"created_at":"2026-12-0%dT01:00:00Z","html_url":"https://run/%d","conclusion":%q}`, id, id, id, conclusion)
	}
	list := func(runs ...string) ([]byte, error) {
		return []byte(`{"workflow_runs":[` + strings.Join(runs, ",") + `]}`), nil
	}
	return func(path string) ([]byte, error) {
		parsed, err := url.Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		query := parsed.Query()
		var id int
		switch {
		case strings.HasSuffix(path, "/zip"):
			fmt.Sscanf(parsed.Path, "repos/o/r/actions/artifacts/%d/zip", &id)
			return artifacts[id], nil
		case strings.HasSuffix(parsed.Path, "/artifacts"):
			fmt.Sscanf(parsed.Path, "repos/o/r/actions/runs/%d/artifacts", &id)
			if _, ok := artifacts[id]; !ok || query.Get("name") != scanArtifact {
				return []byte(`{"artifacts":[]}`), nil
			}
			return []byte(fmt.Sprintf(`{"artifacts":[{"id":%d,"expired":%t}]}`, id, id == expired)), nil
		case parsed.Path == "repos/o/r/actions/runs/2":
			return []byte(run(2, "success")), nil
		case parsed.Path == "repos/o/r/actions/runs/4":
			return []byte(run(4, conclusion)), nil
		case parsed.Path != "repos/o/r/actions/workflows/security-scan.yaml/runs" && parsed.Path != "repos/o/r/actions/workflows/7/runs",
			query.Get("status") != "completed", query.Get("branch") != "main":
		case query.Get("event") == "schedule" && query.Get("created") == "<2026-12-04T01:00:00Z":
			return list(run(2, "failure"), run(1, "success"))
		case query.Get("event") == "schedule" && query.Get("created") == "<2026-12-02T01:00:00Z":
			return list(run(1, "success"))
		case query.Get("page") == "1":
			return list(run(6, "cancelled"), run(5, "cancelled"))
		case query.Get("page") == "2":
			return list(run(4, conclusion), run(3, "success"))
		}
		return nil, fmt.Errorf("unexpected request %s", path)
	}
}

func TestLatestScanWithoutRuns(t *testing.T) {
	empty := func(string) ([]byte, error) { return []byte(`{"workflow_runs":[]}`), nil }
	if _, err := latestScan(empty, "o/r", scanWorkflow); err == nil {
		t.Fatal("expected an error")
	}
}

func TestLoadScanAlerts(t *testing.T) {
	now := time.Date(2026, 12, 4, 1, 30, 0, 0, time.UTC)
	current := scanZip(t, "a", "b")
	for _, c := range []struct {
		name      string
		runID     string
		artifacts map[int][]byte
		expired   int
		wantNew   string
		wantErr   string
	}{
		{"new since the previous scheduled scan", "4", map[int][]byte{4: current, 2: scanZip(t, "a")}, 0, "b", ""},
		{"a push scan is not compared", "4", map[int][]byte{4: current, 3: current, 2: scanZip(t, "a")}, 0, "b", ""},
		{"a scheduled scan without an artifact is passed over", "4", map[int][]byte{4: current, 1: scanZip(t, "a")}, 0, "b", ""},
		{"no earlier artifact", "4", map[int][]byte{4: current}, 0, "a,b", ""},
		{"expired earlier artifact", "4", map[int][]byte{4: current, 2: current}, 2, "a,b", ""},
		{"manual run uses the latest scan that was not cancelled", "", map[int][]byte{4: current, 2: scanZip(t, "a")}, 0, "b", ""},
		{"a newer scan replaces the findings, not what is new", "2", map[int][]byte{4: current, 2: scanZip(t, "a"), 1: scanZip(t, "a")}, 0, "b", ""},
		{"a newer scan without an artifact", "2", map[int][]byte{2: current}, 0, "", "no usable"},
		{"missing artifact", "4", map[int][]byte{2: current}, 0, "", "no usable"},
		{"missing artifact in a manual run", "", map[int][]byte{2: current}, 0, "", "no usable"},
		{"expired artifact", "4", map[int][]byte{4: current}, 4, "", "no usable"},
		{"unreadable artifact", "4", map[int][]byte{4: []byte("x")}, 0, "", "not a valid zip"},
		{"unreadable earlier artifact", "4", map[int][]byte{4: current, 2: []byte("x")}, 0, "", "not a valid zip"},
		{"scanner missing", "4", map[int][]byte{4: zipOf(t, map[string]string{"osv-scanner.sarif": emptySARIF})}, 0, "", "trivy.sarif is missing"},
		{"API error", "9", nil, 0, "", "unexpected request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			alerts, scanURL, err := loadScanAlerts(fakeScans(t, c.artifacts, c.expired, "success"), "o/r", c.runID, now)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) || alerts != nil {
					t.Fatalf("got %v, %v", alerts, err)
				}
				return
			}
			if err != nil || len(alerts) != 2 || scanURL != "https://run/4" {
				t.Fatalf("got %v, %s, %v", alerts, scanURL, err)
			}
			var fresh []string
			for _, alert := range alerts {
				item, _ := attentionFinding(alert, attentionPrefix+"x: y", now, 24*time.Hour)
				if item.URL != scanURL {
					t.Errorf("links %s", item.URL)
				}
				if item.New {
					fresh = append(fresh, item.Package)
				}
			}
			if got := strings.Join(fresh, ","); got != c.wantNew {
				t.Errorf("new: got %s, want %s", got, c.wantNew)
			}
		})
	}
}

// A failed rerun leaves the artifact of the attempt before it.
func TestLoadScanAlertsRejectsAFailedScan(t *testing.T) {
	for _, runID := range []string{"4", "2", ""} {
		scans := fakeScans(t, map[int][]byte{4: scanZip(t, "a"), 2: scanZip(t, "a")}, 0, "failure")
		if alerts, _, err := loadScanAlerts(scans, "o/r", runID, time.Now()); err == nil || !strings.Contains(err.Error(), "did not succeed") || alerts != nil {
			t.Errorf("run %q: got %v, %v", runID, alerts, err)
		}
	}
}
