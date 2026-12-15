import json
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import open_security_fix_prs as fix


def version(text):
    parsed = fix.parse_version(text)
    if parsed is None:
        raise AssertionError(text)
    return parsed


class PolicyTest(unittest.TestCase):
    def test_patch_minor_and_rejected_bumps(self):
        cases = [
            ("1.20.1", ["1.20.2"], False, ("1.20.2", "patch")),
            ("1.85.0", ["1.86.0"], False, ("1.86.0", "minor")),
            ("1.9.0", ["2.0.0"], False, None),
            ("0.35.0", ["0.35.1"], False, ("0.35.1", "patch")),
            ("0.62.0", ["0.64.0"], False, ("0.64.0", "minor")),
            ("0.35.0", ["0.311.3"], False, None),
            ("1.26.11", ["1.26.12", "1.27.5"], True, ("1.26.12", "patch")),
            ("1.26.12", ["1.27.0"], True, None),
            ("1.20.2", ["1.20.2"], False, None),
            ("v0.0.0-20250319", ["1.2.3"], False, None),
        ]
        for current, fixes, toolchain, expected in cases:
            parsed_current = fix.parse_version(current)
            parsed_fixes = [item for item in (fix.parse_version(fix_version) for fix_version in fixes) if item]
            if parsed_current is None:
                self.assertIsNone(expected)
                continue
            chosen = fix.choose_target(parsed_current, parsed_fixes, toolchain=toolchain)
            if expected is None:
                self.assertIsNone(chosen, current)
            else:
                self.assertEqual((chosen[0].raw, chosen[1]), expected, current)

    def test_two_advisories_become_one_pull_request(self):
        raws = [
            fix.Raw("go", "github.com/klauspost/compress", version("1.20.1"), version("1.20.2"), "patch", ".", "CVE-1"),
            fix.Raw("go", "github.com/klauspost/compress", version("1.20.1"), version("1.20.2"), "patch", "hack/create-e2e-accounts", "GO-1"),
        ]
        bumps, skipped = fix.group_bumps(raws, [], set())
        self.assertEqual(skipped, [])
        self.assertEqual(len(bumps), 1)
        self.assertEqual(bumps[0].action, "patch")
        self.assertEqual(bumps[0].vuln_ids, ["CVE-1", "GO-1"])
        self.assertIn(fix.MARKER_PATCH, bumps[0].body())

    def test_an_existing_pull_request_blocks_a_second_one(self):
        raws = [fix.Raw("go", "github.com/klauspost/compress", version("1.20.1"), version("1.20.2"), "patch", ".", "CVE-1")]
        texts = ["build(deps): bump github.com/klauspost/compress from 1.20.1 to 1.20.2"]
        bumps, skipped = fix.group_bumps(raws, texts, set())
        self.assertEqual(bumps, [])
        self.assertEqual(len(skipped), 1)

    def test_a_minor_is_not_marked_for_auto_merge(self):
        raws = [fix.Raw("go", "google.golang.org/grpc", version("1.85.0"), version("1.86.0"), "minor", ".", "GO-9")]
        bumps, _ = fix.group_bumps(raws, [], set())
        self.assertEqual(bumps[0].action, "minor")
        self.assertIn(fix.MARKER_MINOR, bumps[0].body())
        self.assertNotIn(fix.MARKER_PATCH, bumps[0].body())

    def test_trivy_message_and_dev_dependency(self):
        message = "\n".join(
            [
                "Package: dompurify",
                "Installed Version: 3.4.17",
                "Vulnerability CVE-2026-144292",
                "Severity: HIGH",
                "Fixed Version: 3.5.0",
            ]
        )
        self.assertEqual(fix.parse_trivy(message), ("dompurify", "3.4.17", "3.5.0"))
        self.assertTrue(fix.direct_dev_only({"devDependencies": {"eslint": "9.0.0"}}, "eslint"))
        self.assertFalse(fix.direct_dev_only({"dependencies": {"js-yaml": "4.1.0"}, "devDependencies": {}}, "js-yaml"))

    def test_govulncheck_picks_the_called_module(self):
        advisory = {
            "aliases": ["CVE-2026-1"],
            "affected": [
                {"package": {"name": "stdlib"}, "ranges": [{"events": [{"fixed": "1.26.12"}, {"fixed": "1.27.5"}]}]},
                {"package": {"name": "golang.org/x/net"}, "ranges": [{"events": [{"fixed": "0.64.0"}]}]},
            ],
        }
        versions = {
            "stdlib": {".": version("1.26.12")},
            "golang.org/x/net": {".": version("0.62.0")},
        }
        message = "Your code calls vulnerable functions in 1 package (golang.org/x/net/http2)."
        raws, _ = fix.raws_from_govulncheck(message, "GO-2026-7051", advisory, versions, set())
        self.assertEqual([item.name for item in raws], ["golang.org/x/net"])
        self.assertEqual(raws[0].action, "minor")
        ignored, note = fix.raws_from_govulncheck(message, "GO-2026-7051", advisory, versions, {"CVE-2026-1"})
        self.assertEqual(ignored, [])
        self.assertIn("accepted exception", note or "")

    def test_go_file_edits_leave_dependency_versions_alone(self):
        go_mod = "module example\n\ngo 1.26.11\n\nrequire golang.org/x/net v1.26.4\n"
        updated = fix.update_go_mod(go_mod, version("1.26.12"))
        self.assertIn("go 1.26.12\n", updated)
        self.assertIn("v1.26.4\n", updated)
        image = "FROM golang:1.26.11\ncurl go1.26.11.linux-${ARCH}\nFROM node:22.18.0\n"
        rewritten = fix.update_go_images(image, version("1.26.12"))
        self.assertIn("golang:1.26.12", rewritten)
        self.assertIn("go1.26.12.linux", rewritten)
        self.assertIn("node:22.18.0", rewritten)
        self.assertEqual(fix.increment_tag("TAG=v0.0.11\n"), "TAG=v0.0.12\n")

    def test_trivy_go_finding_uses_the_module_copy_that_is_behind(self):
        with TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "go.mod").write_text("module example\n\ngo 1.26.12\n\nrequire github.com/klauspost/compress v1.20.1\n")
            message = "Package: github.com/klauspost/compress\nInstalled Version: v1.20.1\nFixed Version: 1.20.2\n"
            raws, note = fix.raws_from_trivy(message, "go.mod", "CVE-2026-116591", fix.read_go_mods(root), root, set())
            self.assertIsNone(note)
            self.assertEqual(raws[0].action, "patch")
            self.assertEqual(raws[0].target.raw, "1.20.2")

    def test_yarn_dev_dependency_is_skipped(self):
        with TemporaryDirectory() as directory:
            root = Path(directory)
            pkg = root / "evaluation" / "typescript"
            pkg.mkdir(parents=True)
            (pkg / "package.json").write_text(json.dumps({"devDependencies": {"cross-spawn": "6.0.6"}}))
            (pkg / "yarn.lock").write_text('cross-spawn@6.0.6:\n  version "6.0.6"\n')
            message = "Package: cross-spawn\nInstalled Version: 6.0.6\nFixed Version: 6.0.10\n"
            raws, note = fix.raws_from_trivy(
                message, "evaluation/typescript/yarn.lock", "CVE-1", {}, root, set()
            )
            self.assertEqual(raws, [])
            self.assertIn("dev dependency", note or "")


if __name__ == "__main__":
    unittest.main()
