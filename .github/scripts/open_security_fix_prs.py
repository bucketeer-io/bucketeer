"""Open one pull request per fix the daily security scan found.

Patches are marked for auto-merge. A minor of a 1.x module, and a small minor
bump of a 0.x module, is opened for a person to merge. Anything else (a major,
the next Go minor, a 0.x jump large enough to be a different release line, a
version we cannot parse, an accepted exception, a direct dev dependency) is
left as a Security tab alert.

The release app opens the pull request. The built-in token cannot, because a
pull request it opens does not start CI.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path

MAX_PRS = 5
# golang.org/x releases ship security fixes as 0.x minor bumps (0.62.0 to
# 0.64.0). A jump of hundreds of minors is a different release line.
MAX_ZERO_MINOR_DELTA = 10
MARKER_PATCH = "Security-Fix: patch"
MARKER_MINOR = "Security-Fix: minor"
BOT_NAME = "bucketeer-release-bot[bot]"
BOT_EMAIL = "305700469+bucketeer-release-bot[bot]@users.noreply.github.com"
GO_VULN_ID = re.compile(r"^GO-\d{4}-\d+$")
NPM_NAME = re.compile(r"^(?:@[A-Za-z0-9._-]+/)?[A-Za-z0-9._-]+$")
MODULE_PATH = re.compile(r"^[A-Za-z0-9][-A-Za-z0-9._]*(?:/[A-Za-z0-9][-A-Za-z0-9._]*)+$")


@dataclass(frozen=True, order=True)
class Version:
    major: int
    minor: int
    patch: int

    @property
    def raw(self) -> str:
        return f"{self.major}.{self.minor}.{self.patch}"

    def __str__(self) -> str:
        return self.raw


def parse_version(value: str) -> Version | None:
    text = value.strip()
    if text.startswith(("v", "V")):
        text = text[1:]
    text = text.removesuffix("+incompatible")
    match = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", text)
    if match is None:
        return None
    return Version(int(match.group(1)), int(match.group(2)), int(match.group(3)))


def choose_target(current: Version, fixes: list[Version], *, toolchain: bool) -> tuple[Version, str] | None:
    newer = sorted(fix for fix in fixes if fix > current)
    if not newer:
        return None
    same_line = [fix for fix in newer if fix.major == current.major and fix.minor == current.minor]
    if same_line:
        return same_line[0], "patch"
    if toolchain:
        return None
    same_major = [fix for fix in newer if fix.major == current.major]
    if not same_major:
        return None
    target = same_major[0]
    if current.major == 0 and target.minor - current.minor > MAX_ZERO_MINOR_DELTA:
        return None
    return target, "minor"


def version_token_present(text: str, version: Version) -> bool:
    return re.search(rf"(?<![\d.]){re.escape(version.raw)}(?![\d.])", text) is not None


def already_requested(texts: list[str], name: str, target: Version) -> bool:
    for text in texts:
        lowered = text.lower()
        if not version_token_present(lowered, target):
            continue
        if name == "stdlib":
            if re.search(r"\bbump go\b", lowered):
                return True
            continue
        if name.lower() in lowered:
            return True
    return False


def branch_name(ecosystem: str, name: str, target: Version) -> str:
    slug = "go" if ecosystem == "stdlib" else name.replace("/", "-").replace("@", "")
    return f"security-fix/{slug}-{target.raw}"


@dataclass
class Raw:
    ecosystem: str
    name: str
    current: Version
    target: Version
    action: str
    directory: str
    vuln_id: str


@dataclass
class Bump:
    ecosystem: str
    name: str
    current: Version
    target: Version
    action: str
    directories: list[str] = field(default_factory=list)
    vuln_ids: list[str] = field(default_factory=list)

    @property
    def branch(self) -> str:
        return branch_name(self.ecosystem, self.name, self.target)

    def title(self) -> str:
        if self.ecosystem == "stdlib":
            return f"build: bump Go from {self.current} to {self.target}"
        if self.ecosystem == "yarn" and len(self.directories) == 1:
            directory = self.directories[0]
            where = "" if directory == "." else f" in /{directory}"
            return f"build(deps): bump {self.name} from {self.current} to {self.target}{where}"
        return f"build(deps): bump {self.name} from {self.current} to {self.target}"

    def body(self) -> str:
        marker = MARKER_PATCH if self.action == "patch" else MARKER_MINOR
        if self.action == "patch":
            follow = "This is a patch, so it is set to auto-merge when CI passes."
        else:
            follow = "This is not a patch, so it needs a person to merge it."
        ids = ", ".join(self.vuln_ids)
        return (
            f"{marker}\n\n"
            "## Summary\n\n"
            f"The daily security scan found {ids} in `{self.name}` {self.current}, "
            f"fixed in {self.target}. {follow}\n\n"
            "## Test plan\n\n"
            "- [ ] CI passes\n"
        )


def group_bumps(raws: list[Raw], open_texts: list[str], branches: set[str]) -> tuple[list[Bump], list[str]]:
    grouped: dict[tuple[str, str, Version], list[Raw]] = {}
    for raw in raws:
        grouped.setdefault((raw.ecosystem, raw.name, raw.target), []).append(raw)
    bumps: list[Bump] = []
    skipped: list[str] = []
    for (ecosystem, name, target), items in grouped.items():
        current = min(item.current for item in items)
        action = "minor" if any(item.action == "minor" for item in items) else "patch"
        bump = Bump(
            ecosystem=ecosystem,
            name=name,
            current=current,
            target=target,
            action=action,
            directories=sorted({item.directory for item in items}),
            vuln_ids=sorted({item.vuln_id for item in items}),
        )
        if bump.branch in branches or already_requested(open_texts, name, target):
            skipped.append(f"skip {name} {target}: a pull request already exists")
            continue
        bumps.append(bump)
    bumps.sort(key=lambda item: (item.action != "patch", item.name, item.target))
    return bumps, skipped


def is_stdlib_import(package: str) -> bool:
    return "." not in package.split("/")[0]


def called_packages(message: str) -> list[str]:
    match = re.search(r"packages? \(([^)]+)\)", message)
    if match is None:
        return []
    return [part.strip() for part in re.split(r", | and ", match.group(1)) if part.strip()]


def module_for_import(package: str, modules: set[str]) -> str | None:
    if is_stdlib_import(package):
        return "stdlib" if "stdlib" in modules else None
    matches = [name for name in modules if name != "stdlib" and (package == name or package.startswith(name + "/"))]
    if not matches:
        return None
    return max(matches, key=len)


def fixed_versions(entry: dict) -> list[Version]:
    found: list[Version] = []
    for block in entry.get("ranges") or []:
        for event in block.get("events") or []:
            if "fixed" not in event:
                continue
            parsed = parse_version(str(event["fixed"]))
            if parsed is not None:
                found.append(parsed)
    return found


def parse_trivy(message: str) -> tuple[str, str, str] | None:
    fields: dict[str, str] = {}
    for line in message.splitlines():
        if ": " not in line:
            continue
        key, value = line.split(": ", 1)
        fields[key.strip()] = value.strip()
    package = fields.get("Package", "")
    installed = fields.get("Installed Version", "")
    fixed = fields.get("Fixed Version", "")
    if not package or not installed or not fixed:
        return None
    return package, installed, fixed


def ignore_ids(text: str) -> set[str]:
    return set(re.findall(r"^[A-Z]+-[A-Za-z0-9-]+", text, re.M))


def yarn_versions(text: str, name: str) -> list[Version]:
    found: list[Version] = []
    lines = text.splitlines()
    header = (f"{name}@", f'"{name}@')
    for index, line in enumerate(lines):
        if not line.startswith(header):
            continue
        for follow in lines[index + 1 :]:
            if not follow.startswith(" "):
                break
            match = re.fullmatch(r'  version "([^"]+)"', follow)
            if match is None:
                continue
            parsed = parse_version(match.group(1))
            if parsed is not None:
                found.append(parsed)
            break
    return found


def direct_dev_only(package_json: dict, name: str) -> bool:
    deps = package_json.get("dependencies") or {}
    dev = package_json.get("devDependencies") or {}
    return name in dev and name not in deps


def _same_line_behind(current: Version | None, target: Version) -> bool:
    return (
        current is not None
        and current < target
        and current.major == target.major
        and current.minor == target.minor
    )


def update_go_mod(text: str, target: Version) -> str:
    def repl_go(match: re.Match[str]) -> str:
        if not _same_line_behind(parse_version(match.group(1)), target):
            return match.group(0)
        return f"go {target.raw}"

    def repl_toolchain(match: re.Match[str]) -> str:
        if not _same_line_behind(parse_version(match.group(1)), target):
            return match.group(0)
        return f"toolchain go{target.raw}"

    text = re.sub(r"^go (\d+\.\d+\.\d+)$", repl_go, text, flags=re.M)
    return re.sub(r"^toolchain go(\d+\.\d+\.\d+)$", repl_toolchain, text, flags=re.M)


def update_go_images(text: str, target: Version) -> str:
    def repl(match: re.Match[str]) -> str:
        if not _same_line_behind(parse_version(match.group(2)), target):
            return match.group(0)
        return f"{match.group(1)}{target.raw}"

    # `golang:` has to be tried before `go`, or the image tag is rewritten as `golan<version>`.
    return re.sub(r"(golang:|go)(\d+\.\d+\.\d+)", repl, text)


def increment_tag(text: str) -> str:
    def repl(match: re.Match[str]) -> str:
        return f"TAG=v{match.group(1)}.{match.group(2)}.{int(match.group(3)) + 1}"

    return re.sub(r"^TAG=v(\d+)\.(\d+)\.(\d+)$", repl, text, count=1, flags=re.M)


def read_go_mods(root: Path) -> dict[str, dict[str, Version]]:
    found: dict[str, dict[str, Version]] = {}
    for path in sorted(root.glob("**/go.mod")):
        if "vendor" in path.parts or "node_modules" in path.parts:
            continue
        text = path.read_text()
        directory = "." if path.parent == root else str(path.parent.relative_to(root))
        go_line = re.search(r"^go (\S+)", text, re.M)
        if go_line is not None:
            parsed = parse_version(go_line.group(1))
            if parsed is not None:
                found.setdefault("stdlib", {})[directory] = parsed
        for line in text.splitlines():
            stripped = line.strip()
            if stripped.startswith("require "):
                stripped = stripped[len("require ") :]
            parts = stripped.split()
            if len(parts) < 2 or not parts[1].startswith("v"):
                continue
            parsed = parse_version(parts[1])
            if parsed is None:
                continue
            found.setdefault(parts[0], {})[directory] = parsed
    return found


def _candidate(
    ecosystem: str,
    name: str,
    versions: dict[str, Version],
    fixes: list[Version],
    vuln_id: str,
    *,
    toolchain: bool,
) -> list[Raw]:
    raws: list[Raw] = []
    for directory, current in versions.items():
        chosen = choose_target(current, fixes, toolchain=toolchain)
        if chosen is None:
            continue
        target, action = chosen
        raws.append(Raw(ecosystem, name, current, target, action, directory, vuln_id))
    return raws


def raws_from_trivy(
    message: str,
    path: str,
    vuln_id: str,
    versions: dict[str, dict[str, Version]],
    root: Path,
    ignored: set[str],
) -> tuple[list[Raw], str | None]:
    if vuln_id in ignored:
        return [], f"skip {vuln_id}: accepted exception"
    parsed = parse_trivy(message)
    if parsed is None:
        return [], f"skip {vuln_id}: the alert has no package or fixed version"
    package, _installed, fixed_text = parsed
    fixed = parse_version(fixed_text)
    if fixed is None:
        return [], f"skip {vuln_id}: fixed version {fixed_text} is not a release"
    if path.endswith("go.mod"):
        name = "stdlib" if package in {"stdlib", "std"} else package
        if name != "stdlib" and MODULE_PATH.fullmatch(name) is None:
            return [], f"skip {vuln_id}: unexpected module path {name}"
        ecosystem = "stdlib" if name == "stdlib" else "go"
        return _candidate(ecosystem, name, versions.get(name, {}), [fixed], vuln_id, toolchain=name == "stdlib"), None
    if path.endswith("yarn.lock"):
        if NPM_NAME.fullmatch(package) is None:
            return [], f"skip {vuln_id}: unexpected npm package {package}"
        directory = str(Path(path).parent)
        package_json = root / directory / "package.json"
        if not package_json.is_file():
            return [], f"skip {vuln_id}: {directory} has no package.json"
        manifest = json.loads(package_json.read_text())
        if direct_dev_only(manifest, package):
            return [], f"skip {vuln_id}: {package} is a dev dependency"
        locked = yarn_versions((root / path).read_text(), package)
        if not locked:
            return [], f"skip {vuln_id}: {package} is not in {path}"
        raws = _candidate("yarn", package, {directory: min(locked)}, [fixed], vuln_id, toolchain=False)
        if not raws:
            return [], f"skip {package} {fixed}: already at the fixed version, or the bump is out of policy"
        return raws, None
    return [], f"skip {vuln_id}: {path} is not a go.mod or a yarn.lock"


def raws_from_govulncheck(
    message: str,
    vuln_id: str,
    advisory: dict,
    versions: dict[str, dict[str, Version]],
    ignored: set[str],
) -> tuple[list[Raw], str | None]:
    aliases = {vuln_id, *(advisory.get("aliases") or [])}
    if aliases & ignored:
        return [], f"skip {vuln_id}: accepted exception"
    affected = advisory.get("affected") or []
    modules = {(entry.get("package") or {}).get("name", "") for entry in affected}
    modules.discard("")
    imports = called_packages(message)
    if not imports:
        return [], f"skip {vuln_id}: the alert does not name the vulnerable package"
    chosen: set[str] = set()
    for package in imports:
        module = module_for_import(package, modules)
        if module is not None:
            chosen.add(module)
    if not chosen:
        return [], f"skip {vuln_id}: no affected module matches the called package"
    raws: list[Raw] = []
    notes: list[str] = []
    for module in sorted(chosen):
        fixes: list[Version] = []
        for entry in affected:
            if (entry.get("package") or {}).get("name") == module:
                fixes.extend(fixed_versions(entry))
        ecosystem = "stdlib" if module == "stdlib" else "go"
        found = _candidate(ecosystem, module, versions.get(module, {}), fixes, vuln_id, toolchain=module == "stdlib")
        if not found:
            notes.append(f"skip {module} for {vuln_id}: already fixed, or the bump is out of policy")
        raws.extend(found)
    return raws, "; ".join(notes) or None


def run(cmd: list[str], cwd: Path | None = None, env: dict[str, str] | None = None) -> None:
    completed = subprocess.run(cmd, cwd=cwd, env=env, text=True)
    if completed.returncode != 0:
        raise RuntimeError(f"{' '.join(cmd)} exited {completed.returncode}")


def git_text(args: list[str], cwd: Path) -> str:
    completed = subprocess.run(["git", *args], cwd=cwd, text=True, capture_output=True)
    if completed.returncode != 0:
        raise RuntimeError(completed.stderr.strip() or f"git {' '.join(args)} failed")
    return completed.stdout


def write_if_changed(path: Path, updated: str) -> bool:
    current = path.read_text()
    if current == updated:
        return False
    path.write_text(updated)
    return True


def apply_stdlib(root: Path, bump: Bump) -> None:
    changed_dirs: set[str] = set()
    for path in sorted(root.glob("**/go.mod")):
        if "vendor" in path.parts or "node_modules" in path.parts:
            continue
        if write_if_changed(path, update_go_mod(path.read_text(), bump.target)):
            directory = "." if path.parent == root else str(path.parent.relative_to(root))
            changed_dirs.add(directory)
    token_paths = [path for path in root.glob("**/Dockerfile") if "node_modules" not in path.parts]
    devcontainer = root / ".github" / ".devcontainer" / "Dockerfile"
    if devcontainer.is_file():
        token_paths.append(devcontainer)
    changed_docker: set[Path] = set()
    for path in token_paths:
        if write_if_changed(path, update_go_images(path.read_text(), bump.target)):
            changed_docker.add(path)
    for path in changed_docker:
        makefile = path.parent / "Makefile"
        if makefile.is_file():
            write_if_changed(makefile, increment_tag(makefile.read_text()))
    env = os.environ.copy()
    env["GOTOOLCHAIN"] = "auto"
    for directory in sorted(changed_dirs):
        cwd = root if directory == "." else root / directory
        run(["go", "mod", "tidy"], cwd=cwd, env=env)
    tidy_and_build(root, changed_dirs)


def apply_module(root: Path, bump: Bump) -> None:
    if MODULE_PATH.fullmatch(bump.name) is None:
        raise RuntimeError(f"refusing to run go get for {bump.name}")
    env = os.environ.copy()
    env["GOTOOLCHAIN"] = "auto"
    changed: set[str] = set()
    versions = read_go_mods(root).get(bump.name, {})
    for directory, current in versions.items():
        if current >= bump.target:
            continue
        cwd = root if directory == "." else root / directory
        run(["go", "get", f"{bump.name}@v{bump.target}"], cwd=cwd, env=env)
        run(["go", "mod", "tidy"], cwd=cwd, env=env)
        changed.add(directory)
    tidy_and_build(root, changed)


def tidy_and_build(root: Path, directories: set[str]) -> None:
    env = os.environ.copy()
    env["GOTOOLCHAIN"] = "auto"
    env["GOFLAGS"] = "-mod=readonly"
    for directory in sorted(directories):
        cwd = root if directory == "." else root / directory
        run(["go", "build", "./..."], cwd=cwd, env=env)


def apply_yarn(root: Path, bump: Bump) -> None:
    if NPM_NAME.fullmatch(bump.name) is None:
        raise RuntimeError(f"refusing to run yarn upgrade for {bump.name}")
    for directory in bump.directories:
        cwd = root if directory == "." else root / directory
        run(["yarn", "upgrade", f"{bump.name}@{bump.target}", "--ignore-engines"], cwd=cwd)
        run(["yarn", "install", "--frozen-lockfile", "--ignore-engines"], cwd=cwd)


def apply_bump(root: Path, bump: Bump) -> None:
    if bump.ecosystem == "stdlib":
        apply_stdlib(root, bump)
    elif bump.ecosystem == "go":
        apply_module(root, bump)
    elif bump.ecosystem == "yarn":
        apply_yarn(root, bump)
    else:
        raise RuntimeError(f"unknown ecosystem {bump.ecosystem}")


def reset_worktree(root: Path) -> None:
    run(["git", "checkout", "--force", "main"], cwd=root)
    run(["git", "reset", "--hard", "origin/main"], cwd=root)
    run(["git", "clean", "-fd"], cwd=root)


def publish(root: Path, repo: str, bump: Bump) -> None:
    reset_worktree(root)
    apply_bump(root, bump)
    if not git_text(["status", "--porcelain"], root).strip():
        print(f"no file changes for {bump.name} {bump.target}")
        return
    run(["git", "checkout", "-b", bump.branch], cwd=root)
    run(
        [
            "git",
            "-c",
            f"user.name={BOT_NAME}",
            "-c",
            f"user.email={BOT_EMAIL}",
            "commit",
            "-am",
            bump.title(),
        ],
        cwd=root,
    )
    run(["git", "push", "--set-upstream", "origin", bump.branch], cwd=root)
    run(
        ["gh", "pr", "create", "--repo", repo, "--base", "main", "--head", bump.branch, "--title", bump.title(), "--body", bump.body()],
        cwd=root,
    )
    print(f"opened {bump.branch}")


def gh_json(args: list[str], token: str) -> object:
    env = os.environ.copy()
    if token:
        env["GH_TOKEN"] = token
    completed = subprocess.run(["gh", *args], text=True, capture_output=True, env=env)
    if completed.returncode != 0:
        raise RuntimeError(completed.stderr.strip() or "gh api failed")
    return json.loads(completed.stdout)


def flatten_pages(payload: object) -> list[dict]:
    if not isinstance(payload, list):
        raise RuntimeError("unexpected alert payload")
    if payload and isinstance(payload[0], list):
        return [item for page in payload for item in page]
    return payload


def load_alerts(repo: str, token: str) -> list[dict]:
    payload = gh_json(
        ["api", "--paginate", "--slurp", f"repos/{repo}/code-scanning/alerts?state=open&ref=refs/heads/main&per_page=100"],
        token,
    )
    return flatten_pages(payload)


def load_osv(vuln_id: str) -> dict:
    if GO_VULN_ID.fullmatch(vuln_id) is None:
        raise RuntimeError(f"refusing to fetch advisory {vuln_id}")
    with urllib.request.urlopen(f"https://api.osv.dev/v1/vulns/{vuln_id}", timeout=30) as response:
        return json.loads(response.read().decode())


def open_pr_texts(repo: str, token: str) -> tuple[list[str], set[str]]:
    payload = gh_json(
        ["pr", "list", "--repo", repo, "--state", "open", "--limit", "100", "--json", "title,body,headRefName"],
        token,
    )
    if not isinstance(payload, list):
        raise RuntimeError("unexpected pull request payload")
    texts = [f"{item.get('title') or ''}\n{item.get('body') or ''}" for item in payload]
    branches = {item.get("headRefName") or "" for item in payload}
    return texts, branches


def collect(root: Path, repo: str, alert_token: str, pr_token: str) -> tuple[list[Bump], list[str]]:
    ignored = ignore_ids((root / ".trivyignore").read_text()) if (root / ".trivyignore").is_file() else set()
    versions = read_go_mods(root)
    advisories: dict[str, dict] = {}
    raws: list[Raw] = []
    notes: list[str] = []
    for alert in load_alerts(repo, alert_token):
        rule = alert.get("rule") or {}
        if rule.get("severity") != "error":
            continue
        tool = ((alert.get("tool") or {}).get("name") or "").lower()
        instance = alert.get("most_recent_instance") or {}
        message = (instance.get("message") or {}).get("text") or ""
        path = (instance.get("location") or {}).get("path") or ""
        vuln_id = rule.get("id") or ""
        if tool == "trivy":
            found, note = raws_from_trivy(message, path, vuln_id, versions, root, ignored)
        elif tool == "govulncheck":
            if GO_VULN_ID.fullmatch(vuln_id) is None:
                notes.append(f"skip {vuln_id or 'govulncheck'}: unexpected advisory id")
                continue
            if vuln_id not in advisories:
                advisories[vuln_id] = load_osv(vuln_id)
            found, note = raws_from_govulncheck(message, vuln_id, advisories[vuln_id], versions, ignored)
        else:
            continue
        raws.extend(found)
        if note:
            notes.append(note)
    texts, branches = open_pr_texts(repo, pr_token)
    bumps, skipped = group_bumps(raws, texts, branches)
    return bumps, notes + skipped


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--max-prs", type=int, default=MAX_PRS)
    args = parser.parse_args()
    root = Path(git_text(["rev-parse", "--show-toplevel"], Path.cwd()).strip())
    repo = os.environ.get("GITHUB_REPOSITORY", "bucketeer-io/bucketeer")
    pr_token = os.environ.get("GH_TOKEN", "")
    alert_token = os.environ.get("ALERT_TOKEN") or pr_token
    if args.apply and not pr_token:
        raise SystemExit("GH_TOKEN is not set")
    bumps, notes = collect(root, repo, alert_token, pr_token)
    for note in notes:
        print(note)
    if len(bumps) > args.max_prs:
        for bump in bumps[args.max_prs :]:
            print(f"skip {bump.name} {bump.target}: the run limit is {args.max_prs}")
        bumps = bumps[: args.max_prs]
    if not bumps:
        print("nothing to open")
        return
    for bump in bumps:
        print(f"{'open' if args.apply else 'would open'} {bump.action} {bump.title()}")
    if not args.apply:
        return
    failures = 0
    for bump in bumps:
        try:
            publish(root, repo, bump)
        except Exception as error:
            failures += 1
            print(f"failed {bump.branch}: {error}")
            try:
                reset_worktree(root)
            except Exception as reset_error:
                print(f"could not reset the worktree: {reset_error}")
    if failures:
        raise SystemExit(f"{failures} pull request(s) failed")


if __name__ == "__main__":
    main()
