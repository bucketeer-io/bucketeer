#!/usr/bin/env bash
# Checks a pull request of bucketeer's security-bump workflow before it is
# merged: the release app opened it, its branch is in this repository, and all
# it does is move the pinned SHA of bucketeer's workflows and actions forward,
# to one commit on bucketeer's main branch.
#
# Everything is read from the API again, for the commit whose checks passed.
# Writes merge=true to $GITHUB_OUTPUT when it all holds. Otherwise the pull
# request is left for a person.
#
# Inputs (environment): REPO, NUMBER, HEAD_SHA, BOT, GH_TOKEN.
set -euo pipefail

source_repo=bucketeer-io/bucketeer
# The same pattern as in tools/security-bump/bump.go.
reference='(^|[^A-Za-z0-9._/-])(bucketeer-io/bucketeer/\.github/[A-Za-z0-9._/-]+@)[0-9a-f]{40}'
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

leave() {
  echo "::warning::Left for a person: $1"
  exit 0
}

gh api "repos/${REPO}/pulls/${NUMBER}" > "$work/pr.json"
jq -e --arg bot "$BOT" --arg repo "$REPO" --arg head "$HEAD_SHA" '
  .user.login == $bot and .head.repo.full_name == $repo and .head.sha == $head
  and .base.ref == .base.repo.default_branch
  and ((.body // "") | startswith("Security-Bump:"))' "$work/pr.json" > /dev/null \
  || leave "it is not a bump pull request of ${BOT}, or it has changed since its checks ran"

# A pull request is compared with the commit its branch started from.
base=$(jq -r .base.sha "$work/pr.json")
base=$(gh api "repos/${REPO}/compare/${base}...${HEAD_SHA}?per_page=1" --jq .merge_base_commit.sha)

gh api --paginate "repos/${REPO}/pulls/${NUMBER}/files?per_page=100" \
  --jq '.[] | [.status, .filename] | @tsv' > "$work/files"
[ -s "$work/files" ] || leave "it changes no files"

pins() { { grep -oE "$reference" "$1" || true; } | grep -oE '[0-9a-f]{40}$' || true; }
without_pins() { sed -E "s#${reference}#\\1\\2SHA#g" "$1"; }

while IFS=$'\t' read -r status name; do
  [ "$status" = "modified" ] && [[ "$name" =~ ^\.github/workflows/[A-Za-z0-9._-]+\.ya?ml$ ]] \
    || leave "it changes more than the workflow files"
  for side in old new; do
    commit=$base
    [ "$side" = "new" ] && commit=$HEAD_SHA
    gh api -H "Accept: application/vnd.github.raw+json" "repos/${REPO}/contents/${name}?ref=${commit}" > "$work/$side"
    without_pins "$work/$side" > "$work/$side.rest"
    pins "$work/$side" >> "$work/$side.pins"
  done
  cmp -s "$work/old.rest" "$work/new.rest" || leave "it changes more than the pinned SHAs"
done < "$work/files"

sort -u "$work/new.pins" -o "$work/new.pins"
[ "$(wc -l < "$work/new.pins")" -eq 1 ] || leave "it does not move every reference to one SHA"
new=$(cat "$work/new.pins")

# "ahead" is the only answer when the second commit is a later one on the same
# history. A commit of a fork, which GitHub also serves here, is "diverged".
status_between() { gh api "repos/${source_repo}/compare/$1...$2?per_page=1" --jq .status; }
case "$(status_between "$new" main)" in
  ahead|identical) ;;
  *) leave "the new SHA is not on bucketeer's main branch" ;;
esac
for old in $(sort -u "$work/old.pins"); do
  case "$(status_between "$old" "$new")" in
    ahead|identical) ;;
    *) leave "the new SHA is older than the one it replaces" ;;
  esac
done

echo "merge=true" >> "$GITHUB_OUTPUT"
