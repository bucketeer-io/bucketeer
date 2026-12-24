package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
	"time"
)

// A private repository has no code scanning alerts without GitHub Code
// Security, so there the findings come from the SARIF files the scan run
// keeps in an artifact (see security-scan-shared.yaml). The scan only creates
// that artifact when every scanner succeeded. Anything missing or unreadable
// is an error, never "no findings": the bot closes its fixes whose finding is
// gone.
const (
	scanArtifact = "security-scan-sarif"
	scanWorkflow = "security-scan.yaml"
)

// apiGet reads a path of the GitHub REST API.
type apiGet func(path string) ([]byte, error)

type scanRun struct {
	ID         int64  `json:"id"`
	WorkflowID int64  `json:"workflow_id"`
	CreatedAt  string `json:"created_at"`
	HTMLURL    string `json:"html_url"`
	Conclusion string `json:"conclusion"`
}

// loadScanAlerts returns the findings of the latest scan of the base branch as
// alerts, and the URL of that scan. runID is the scan that started this run,
// or empty in a manual run. A finding is dated now, which makes it new, when
// the scheduled scan before runID did not have it; the others get no date.
func loadScanAlerts(get apiGet, repo, runID string, now time.Time) ([]codeAlert, string, error) {
	trigger, scan, err := findScans(get, repo, runID)
	if err != nil {
		return nil, "", err
	}
	// A failed rerun keeps the artifact of the attempt before it.
	if scan.Conclusion != "success" {
		return nil, "", fmt.Errorf("scan run %s did not succeed: %s", scan.HTMLURL, scan.Conclusion)
	}
	alerts, ok, err := runAlerts(get, repo, scan)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", fmt.Errorf("scan run %s has no usable %s artifact", scan.HTMLURL, scanArtifact)
	}
	known, err := previousFindings(get, repo, trigger)
	if err != nil {
		return nil, "", err
	}
	for i := range alerts {
		if !known[findingKey(alerts[i])] {
			alerts[i].CreatedAt = now.UTC().Format(time.RFC3339)
		}
	}
	return alerts, scan.HTMLURL, nil
}

// findScans returns the scan that started this run and the one to read the
// findings from. They differ when a scheduled scan finishes after a newer
// push scan: its findings are out of date, and using them would close a fix
// the newer scan has just opened.
func findScans(get apiGet, repo, runID string) (trigger, scan scanRun, err error) {
	if runID == "" {
		scan, err = latestScan(get, repo, scanWorkflow)
		return scan, scan, err
	}
	if err = getJSON(get, "repos/"+repo+"/actions/runs/"+url.PathEscape(runID), &trigger); err != nil {
		return trigger, scan, err
	}
	scan, err = latestScan(get, repo, fmt.Sprint(trigger.WorkflowID))
	if err == nil && scan.CreatedAt < trigger.CreatedAt {
		scan = trigger
	}
	return trigger, scan, err
}

// latestScan returns the latest completed scan that was not cancelled. A
// newer scan replaces a cancelled one.
func latestScan(get apiGet, repo, workflow string) (scanRun, error) {
	for page := 1; ; page++ {
		runs, err := completedScans(get, repo, workflow, fmt.Sprintf("&page=%d", page))
		if err != nil {
			return scanRun{}, err
		}
		if len(runs) == 0 {
			return scanRun{}, fmt.Errorf("no completed scan on %s", baseBranch)
		}
		for _, run := range runs {
			if run.Conclusion != "cancelled" {
				return run, nil
			}
		}
	}
}

// completedScans lists one page of the completed runs of the scan workflow on
// the base branch, newest first.
func completedScans(get apiGet, repo, workflow, filter string) ([]scanRun, error) {
	var list struct {
		Runs []scanRun `json:"workflow_runs"`
	}
	err := getJSON(get, "repos/"+repo+"/actions/workflows/"+workflow+"/runs?status=completed&per_page=30&branch="+url.QueryEscape(baseBranch)+filter, &list)
	return list.Runs, err
}

// previousFindings returns the findings of the last scheduled scan before
// run that still has its artifact, or none when there is no such scan. One
// page of daily scans goes back further than the artifacts are kept.
func previousFindings(get apiGet, repo string, run scanRun) (map[string]bool, error) {
	runs, err := completedScans(get, repo, fmt.Sprint(run.WorkflowID), "&event=schedule&created="+url.QueryEscape("<"+run.CreatedAt))
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, earlier := range runs {
		alerts, ok, err := runAlerts(get, repo, earlier)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		for _, alert := range alerts {
			known[findingKey(alert)] = true
		}
		break
	}
	return known, nil
}

// findingKey identifies a finding across scans. The message is left out,
// because it can change while the finding stays.
func findingKey(alert codeAlert) string {
	pkg, _, _, _ := parseTrivy(alert.MostRecentInstance.Message.Text)
	return strings.Join([]string{alert.Tool.Name, alert.Rule.ID, alert.MostRecentInstance.Location.Path, pkg}, "\n")
}

// runAlerts reads the findings of one scan run. It returns false when the run
// has no artifact, or only an expired one.
func runAlerts(get apiGet, repo string, run scanRun) ([]codeAlert, bool, error) {
	var list struct {
		Artifacts []struct {
			ID      int64 `json:"id"`
			Expired bool  `json:"expired"`
		} `json:"artifacts"`
	}
	if err := getJSON(get, fmt.Sprintf("repos/%s/actions/runs/%d/artifacts?per_page=100&name=%s", repo, run.ID, scanArtifact), &list); err != nil {
		return nil, false, err
	}
	// Running a scan again adds an artifact with the same name.
	var newest int64
	usable := false
	for _, artifact := range list.Artifacts {
		if artifact.ID > newest {
			newest, usable = artifact.ID, !artifact.Expired
		}
	}
	if !usable {
		return nil, false, nil
	}
	data, err := get(fmt.Sprintf("repos/%s/actions/artifacts/%d/zip", repo, newest))
	if err != nil {
		return nil, false, err
	}
	alerts, err := alertsFromZip(data)
	if err != nil {
		return nil, false, fmt.Errorf("artifact %d of %s: %w", newest, run.HTMLURL, err)
	}
	for i := range alerts {
		alerts[i].HTMLURL = run.HTMLURL
	}
	return alerts, true, nil
}

func alertsFromZip(data []byte) ([]codeAlert, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var alerts []codeAlert
	seen := map[string]bool{}
	for _, file := range archive.File {
		if path.Ext(file.Name) != ".sarif" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		text, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		found, err := alertsFromSARIF(text)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name, err)
		}
		alerts = append(alerts, found...)
		seen[path.Base(file.Name)] = true
	}
	// govulncheck only runs when the repository has Go modules.
	for _, name := range []string{"trivy.sarif", "osv-scanner.sarif"} {
		if !seen[name] {
			return nil, fmt.Errorf("%s is missing", name)
		}
	}
	return alerts, nil
}

// alertsFromSARIF converts the results of a SARIF file the way code scanning
// does. Its rule severity is the SARIF level: the one of the result, else the
// default of the rule, else "warning".
func alertsFromSARIF(text []byte) ([]codeAlert, error) {
	var log struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID      string `json:"id"`
						Default struct {
							Level string `json:"level"`
						} `json:"defaultConfiguration"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID  string `json:"ruleId"`
				Level   string `json:"level"`
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
				Locations []struct {
					Physical struct {
						Artifact struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(text, &log); err != nil {
		return nil, err
	}
	if len(log.Runs) == 0 {
		return nil, fmt.Errorf("no runs")
	}
	var alerts []codeAlert
	for _, run := range log.Runs {
		if run.Tool.Driver.Name == "" {
			return nil, fmt.Errorf("a run without a tool name")
		}
		levels := map[string]string{}
		for _, rule := range run.Tool.Driver.Rules {
			levels[rule.ID] = rule.Default.Level
		}
		for _, result := range run.Results {
			if result.RuleID == "" || len(result.Locations) == 0 {
				return nil, fmt.Errorf("a result without a rule or a location")
			}
			file, err := url.PathUnescape(result.Locations[0].Physical.Artifact.URI)
			if err != nil {
				return nil, err
			}
			var alert codeAlert
			alert.Tool.Name = run.Tool.Driver.Name
			alert.Rule.ID = result.RuleID
			alert.Rule.Severity = "warning"
			for _, level := range []string{levels[result.RuleID], result.Level} {
				if level != "" {
					alert.Rule.Severity = level
				}
			}
			alert.MostRecentInstance.Message.Text = result.Message.Text
			alert.MostRecentInstance.Location.Path = file
			alerts = append(alerts, alert)
		}
	}
	return alerts, nil
}

func getJSON(get apiGet, path string, into any) error {
	payload, err := get(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := json.Unmarshal(payload, into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
