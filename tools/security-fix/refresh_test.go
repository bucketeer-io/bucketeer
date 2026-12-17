package main

import "testing"

func TestOwnFixes(t *testing.T) {
	prs := []pullRequest{
		{Number: 1, Author: "bot[bot]", Body: "Security-Fix: yes", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "main"},
		{Number: 2, Author: "dependabot[bot]", Body: "Bumps x", HeadRefName: "dependabot/go_modules/x-1.0.0"},
		{Number: 3, Author: "bot[bot]", Body: "Release 1.0.0", HeadRefName: "release-please--branches--main"},
		{Number: 4, Author: "someone", Body: "Security-Fix: copied", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "main"},
		{Number: 5, Author: "bot[bot]", Body: "Security-Fix: yes", HeadRefName: "security-fix/x-1.0.0", BaseRefName: "release-1.0"},
	}
	if got := onBase(prs, "main"); len(got) != 2 || got[0].Number != 1 || got[1].Number != 4 {
		t.Fatalf("onBase = %+v", got)
	}
	own := ownFixes(onBase(prs, "main"), "bot[bot]")
	if len(own) != 1 || own[0].Number != 1 {
		t.Fatalf("own = %+v", own)
	}
	if got := ownFixes(prs, ""); got != nil {
		t.Fatalf("no bot name: %+v", got)
	}
	others := withoutPRs(prs, own)
	if len(others) != 4 || others[0].Number != 2 {
		t.Fatalf("others = %+v", others)
	}
}

func TestNeededFor(t *testing.T) {
	needed := []bump{{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "0.40.0")}}
	same := pullRequest{HeadRefName: needed[0].branch()}
	if item, ok := neededFor(same, needed); !ok || item.name != "golang.org/x/net" {
		t.Fatalf("same target: %+v %v", item, ok)
	}
	older := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0"))}
	if _, ok := neededFor(older, needed); ok {
		t.Fatal("a fix replaced by a newer target is still needed")
	}
}

func TestObsolete(t *testing.T) {
	newer := bump{ecosystem: "go", name: "golang.org/x/net", target: mustVersion(t, "0.40.0")}
	body := "Security-Fix: patch\r\nAdvisories: 1\r\nAdvisory: GO-2026-0001\r\n\r\n## Summary\nAdvisory: GO-2026-9999\n"
	older := pullRequest{HeadRefName: branchName("go", "golang.org/x/net", mustVersion(t, "0.39.0")), Body: body}
	if ids := headerAdvisories(body); len(ids) != 1 || ids[0] != "GO-2026-0001" {
		t.Fatalf("headerAdvisories = %v", ids)
	}
	if !obsolete(older, []bump{newer}, map[string]bool{"GO-2026-0001": true}) {
		t.Fatal("a fix replaced by a newer target is not obsolete")
	}
	other := bump{ecosystem: "go", name: "golang.org/x/net-extra", target: mustVersion(t, "0.40.0")}
	if obsolete(pullRequest{HeadRefName: branchName("go", "golang.org/x/net-extra-tools", mustVersion(t, "1.0.0")), Body: body}, []bump{other}, map[string]bool{"GO-2026-0001": true}) {
		t.Fatal("a package whose name starts with another package's is obsolete")
	}
	if obsolete(older, nil, map[string]bool{"GO-2026-0001": true}) {
		t.Fatal("a fix whose advisory is still open is obsolete")
	}
	if !obsolete(older, nil, map[string]bool{"GO-2026-9999": true}) {
		t.Fatal("a fix whose advisories are all closed is not obsolete")
	}
	if obsolete(pullRequest{HeadRefName: older.HeadRefName}, nil, nil) {
		t.Fatal("a fix without advisories is obsolete")
	}
}

func TestNeedsRebuild(t *testing.T) {
	for state, want := range map[string]bool{
		"dirty":    true,
		"behind":   true,
		"clean":    false,
		"blocked":  false,
		"unstable": false,
		"unknown":  false,
	} {
		if got := needsRebuild(state); got != want {
			t.Errorf("%s: got %v", state, got)
		}
	}
}
