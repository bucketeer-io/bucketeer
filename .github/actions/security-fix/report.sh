#!/usr/bin/env bash
# Builds the Slack messages of the security-fix action from the planner's
# report (-report) and the bot's pull requests.
#
#   MODE=daily   a message, with @here, only when something needs a person:
#                a finding the bot cannot fix that first appeared within the
#                last day, a critical one for as long as it is open, or a fix
#                pull request still open after a day. It ends with the number
#                of open findings.
#   MODE=weekly  the summary of the last seven days: what was merged, what
#                still needs a person, and how many findings are open.
#   MODE=both    both of the above.
#
# Writes $OUT_DIR/daily.json and $OUT_DIR/weekly.json when there is something
# to send, and daily=true / weekly=true to $GITHUB_OUTPUT.
#
# Inputs (environment): MODE, REPORT_FILE, REPOSITORY, BOT_LOGIN, BASE_BRANCH,
# SERVER_URL, GH_TOKEN, OUT_DIR. OPEN_PRS_FILE and MERGED_PRS_FILE replace the
# GitHub API calls with saved responses, for testing.
set -euo pipefail

# Where the findings are: the scan run in a private repository, else the
# Security tab.
findings_url=$(jq -r '.scan_url // ""' "$REPORT_FILE")
findings_label="Security scan"
if [ -z "$findings_url" ]; then
  findings_url="${SERVER_URL}/${REPOSITORY}/security/code-scanning"
  findings_label="Security tab"
fi
repo_url="${SERVER_URL}/${REPOSITORY}"
output="${GITHUB_OUTPUT:-/dev/null}"
mkdir -p "$OUT_DIR"

# Open pull requests of the bot that have not merged after a day.
if [ -n "${OPEN_PRS_FILE:-}" ]; then
  open_prs=$(cat "$OPEN_PRS_FILE")
else
  open_prs=$(gh api --paginate --slurp "repos/${REPOSITORY}/pulls?state=open&base=${BASE_BRANCH}&per_page=100" | jq 'add // []')
fi
stuck=$(jq --arg bot "$BOT_LOGIN" '[.[]
  | select(.user.login == $bot and ((.body // "") | startswith("Security-Fix:")))
  | select((.created_at | fromdateiso8601) < (now - 86400))
  | {number, title, url: .html_url}]' <<<"$open_prs")

# Shared jq helpers: escape text for Slack, and format one line per item.
helpers='
def esc: gsub("&"; "&amp;") | gsub("<"; "&lt;") | gsub(">"; "&gt;");
def attention_line:
  "• " +
  (if .package == "" then ((.ids // []) | if length > 0 then join(", ") else "alert" end | esc)
   elif .ecosystem == "Go" then "Go \(.installed | esc)" + (if .fixed != "" then " → \(.fixed | esc)" else "" end)
   else "\(.ecosystem) `\(.package | esc)` \(.installed | esc)" + (if .fixed != "" then " → \(.fixed | esc)" else "" end)
   end) +
  ": \(.reason | esc)" +
  (if (.url // "") != "" then " (<\(.url)|\(((.ids // [])[0] // "alert") | esc)>)" else "" end);
def stuck_line: "• <\(.url)|#\(.number)> \(.title | esc)";
# A titled list of at most 15 lines that stays under the 3,000 characters
# Slack allows in one section.
def listed($title; $lines):
  ($lines | length) as $n
  | reduce $lines[] as $line ({text: $title, shown: 0, full: false};
      if .full or .shown >= 15 or (.text | length) + ($line | length) > 2800 then .full = true
      else .text += "\n" + $line | .shown += 1 end)
  | .text + (if .shown < $n then "\n…and \($n - .shown) more" else "" end);
'

if [ "$MODE" = "daily" ] || [ "$MODE" = "both" ]; then
  jq -n --slurpfile report "$REPORT_FILE" --argjson stuck "$stuck" \
    --arg repo "$REPOSITORY" --arg tab "$findings_url" "$helpers"'
    ($report[0].attention | map(select(.new))) as $new
    | ($report[0].attention | map(select(.critical and (.new | not)))) as $critical
    | $report[0].open_findings as $open
    | if ($new | length) == 0 and ($critical | length) == 0 and ($stuck | length) == 0 then empty else
      {
        text: "<!here>",
        attachments: [{
          title: "\($repo): security needs attention",
          title_link: $tab,
          color: "danger",
          mrkdwn_in: ["text"],
          text: ([
            (if ($new | length) > 0 then
              listed("*New vulnerabilities the bot can'"'"'t fix:*"; $new | map(attention_line))
             else empty end),
            (if ($critical | length) > 0 then
              listed("*Critical vulnerabilities still open:* the bot can'"'"'t fix them."; $critical | map(attention_line))
             else empty end),
            (if ($stuck | length) > 0 then
              listed("*Security fixes not merged after a day:* check their CI, then fix or close them."; $stuck | map(stuck_line))
             else empty end),
            (if $open > 0 then "*Open findings:* \($open)" else empty end)
          ] | join("\n\n"))
        }]
      } end' > "$OUT_DIR/daily.json"
  if [ -s "$OUT_DIR/daily.json" ]; then
    echo "daily=true" >> "$output"
  fi
fi

if [ "$MODE" = "weekly" ] || [ "$MODE" = "both" ]; then
  # The seven full days before today, in JST (UTC+9).
  until=$(jq -rn '((now + 32400) / 86400 | floor) * 86400 - 32400 | todate')
  since=$(jq -rn --arg until "$until" '$until | fromdateiso8601 - 7 * 86400 | todate')
  if [ -n "${MERGED_PRS_FILE:-}" ]; then
    merged=$(cat "$MERGED_PRS_FILE")
  else
    merged=$(gh api --paginate -X GET search/issues \
      -f q="repo:${REPOSITORY} is:pr is:merged author:app/${BOT_LOGIN%\[bot\]} merged:${since}..${until}" \
      -f per_page=100 --jq '.items[]' | jq -s .)
  fi
  jq -n --slurpfile report "$REPORT_FILE" --argjson stuck "$stuck" --argjson merged "$merged" \
    --arg repo "$REPOSITORY" --arg repo_url "$repo_url" --arg tab "$findings_url" --arg tab_label "$findings_label" "$helpers"'
    def header_value($body; $key): ($body | split("\n\n")[0] | split("\n")
      | map(select(startswith($key + ": ")) | ltrimstr($key + ": ")) | .[0] // "");
    def merged_line:
      (.body // "" | gsub("\r"; "")) as $body
      | header_value($body; "Security-Fix") as $kind
      | header_value($body; "Ecosystem") as $eco
      | header_value($body; "Package") as $pkg
      | "• " +
        (if $eco == "Go" then "Go \(header_value($body; "From") | esc) → \(header_value($body; "To") | esc)"
         elif $eco != "" then "\($eco | esc) `\($pkg | esc)` \(header_value($body; "From") | esc) → \(header_value($body; "To") | esc)"
         else (.title | esc) end) +
        (if $kind != "" then " (\($kind | esc))" else "" end) +
        " <\(.html_url)|#\(.number)>";
    ($merged | map(select((.body // "") | startswith("Security-Fix:")))) as $fixes
    | ($fixes | map((.body // "" | gsub("\r"; "")) as $b | header_value($b; "Advisories") | tonumber? // 1) | add // 0) as $fixed
    | $report[0].attention as $attention
    | (($attention | length) + ($stuck | length)) as $needs
    | $report[0].open_findings as $open
    | (if $needs > 0 then ":warning: \($needs) security \(if $needs == 1 then "issue needs" else "issues need" end) attention"
       elif $fixed > 0 then ":tada: \($fixed) \(if $fixed == 1 then "vulnerability" else "vulnerabilities" end) fixed this week!"
       elif $open > 0 then ":hammer_and_wrench: \($open) \(if $open == 1 then "vulnerability is" else "vulnerabilities are" end) being fixed"
       else ":tada: No vulnerabilities this week!" end) as $header
    | ([
        (if ($fixes | length) > 0 then
          listed("*Merged this week (\($fixes | length)):*"; $fixes | map(merged_line))
         else empty end),
        (if $needs > 0 then
          listed("*Needs attention (\($needs)):*"; ($attention | map(attention_line)) + ($stuck | map(stuck_line)))
         else empty end),
        (if $open > 0 and $needs == 0 then "*Open findings:* \($open), with fixes in progress"
         elif $open > 0 then "*Open findings:* \($open)"
         elif ($fixes | length) == 0 then "Nothing to fix, and no open findings."
         else "No open findings." end)
      ]) as $sections
    | {
        text: "\($repo): \($header | gsub(":[a-z_]+: "; ""))",
        blocks: [
          {type: "header", text: {type: "plain_text", text: $header, emoji: true}},
          ($sections[] | {type: "section", text: {type: "mrkdwn", text: .}}),
          {type: "context", elements: [{type: "mrkdwn", text: "<\($repo_url)|\($repo)> · <\($tab)|\($tab_label)>"}]}
        ]
      }' > "$OUT_DIR/weekly.json"
  echo "weekly=true" >> "$output"
fi
