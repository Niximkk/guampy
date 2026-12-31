import importlib.util
import contextlib
import io
import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("build_all", ROOT / "scripts/build_all.py")
build_all = importlib.util.module_from_spec(spec)
assert spec and spec.loader
spec.loader.exec_module(build_all)


class BuildAllTests(unittest.TestCase):
    def config(self, root: Path, workspace: Path) -> Path:
        path = root / "config.json"
        path.write_text(json.dumps({"workspace": str(workspace), "jobs": 2, "download_toolchains": False,
                                    "private_inputs": {"base_boot": "", "vintf_matrix": "", "base_dtb": "", "system_trusted_keys": ""}}))
        return path

    def test_dry_run_does_not_create_workspace_and_lists_stages(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            config = self.config(root, workspace)
            cfg, resolved = build_all.load_config(config)
            runner = build_all.Orchestrator(cfg, resolved, True)
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(runner.execute(), 0)
            self.assertFalse(workspace.exists())
            self.assertEqual(runner.plan[0][0], "bootstrap")
            self.assertEqual(runner.plan[-2][0], "stage")
            self.assertEqual(runner.plan[-1][0], "artifact-validation")

    def test_missing_private_inputs_block_before_workspace_creation(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            with self.assertRaisesRegex(ValueError, "base_boot"):
                runner._preflight()
            self.assertFalse(workspace.exists())

    def test_missing_host_dependency_blocks_before_workspace_creation(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            boot, matrix = root / "boot.img", root / "matrix.xml"
            boot.write_bytes(b"private boot input")
            matrix.write_text("<compatibility-matrix />\n")
            config = root / "config.json"
            config.write_text(json.dumps({"workspace": str(workspace), "private_inputs":
                {"base_boot": str(boot), "vintf_matrix": str(matrix)}}))
            cfg, resolved = build_all.load_config(config)
            runner = build_all.Orchestrator(cfg, resolved, False)
            response = SimpleNamespace(returncode=3, stdout=json.dumps({"blockers": ["missing host command: make"]}), stderr="")
            with mock.patch.object(build_all.subprocess, "run", return_value=response):
                with self.assertRaisesRegex(ValueError, "host preflight blockers: missing host command: make"):
                    runner._preflight()
            self.assertFalse(workspace.exists())

    def test_resume_checksum_invalidation_and_downstream_rebuild(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            artifact = workspace / "one.bin"
            downstream = workspace / "two.bin"
            runner.plan = [("one", [("fake", {})], ["one.bin"], [artifact]),
                           ("two", [("fake", {})], ["two.bin"], [downstream])]
            runner._preflight = lambda: None
            calls = []

            def fake_run(name, _commands, expected):
                calls.append(name)
                out = workspace / expected[0]
                out.parent.mkdir(parents=True, exist_ok=True)
                out.write_text(name + str(len(calls)))

            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two"])
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two"])
            artifact.write_text("tampered")
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two", "one", "two"])
            self.assertTrue(list((workspace / ".guampy/stale").rglob("one.bin")))

    def test_interrupted_stage_is_quarantined_and_rebuilt(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            artifact = workspace / "artifact.bin"
            runner.plan = [("fake", [("fake", {})], ["artifact.bin"], [artifact])]
            runner._preflight = lambda: None

            def interrupted(_name, _commands, _expected):
                workspace.mkdir(parents=True, exist_ok=True)
                artifact.write_bytes(b"partial")
                raise RuntimeError("simulated compiler failure")

            runner._run = interrupted
            with self.assertRaisesRegex(RuntimeError, "simulated compiler failure"):
                with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            runner._run = lambda _name, _commands, expected: (artifact.write_bytes(b"complete"))
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(artifact.read_bytes(), b"complete")
            self.assertTrue(list((workspace / ".guampy/stale").rglob("artifact.bin")))

    def test_keyboard_interrupt_preserves_completed_stage_and_rebuilds_partial_stage(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            one, two = workspace / "one.bin", workspace / "two.bin"
            runner.plan = [("one", [("fake", {})], ["one.bin"], [one]),
                           ("two", [("fake", {})], ["two.bin"], [two])]
            runner._preflight = lambda: None
            calls = []

            def interrupted(name, _commands, expected):
                calls.append(name)
                out = workspace / expected[0]
                out.parent.mkdir(parents=True, exist_ok=True)
                if name == "two" and calls.count("two") == 1:
                    out.write_bytes(b"partial")
                    raise KeyboardInterrupt
                out.write_bytes(name.encode())

            runner._run = interrupted
            with contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(KeyboardInterrupt): runner.execute()
            runner._run = interrupted
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two", "two"])
            self.assertEqual(one.read_bytes(), b"one")
            self.assertEqual(two.read_bytes(), b"two")
            self.assertTrue(list((workspace / ".guampy/stale").rglob("two.bin")))

    def test_invalid_workspace_path_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "config.json"
            path.write_text(json.dumps({"workspace": str(ROOT / "generated")}))
            with self.assertRaisesRegex(ValueError, "outside the Guampy checkout"):
                build_all.load_config(path)

    def test_source_stage_identity_ignores_later_patch_worktree_changes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            source = workspace / "sources/sources/kernel"
            source.mkdir(parents=True)
            import subprocess
            subprocess.run(["git", "init", "-q", str(source)], check=True)
            subprocess.run(["git", "-C", str(source), "config", "user.name", "Test"], check=True)
            subprocess.run(["git", "-C", str(source), "config", "user.email", "test@example.invalid"], check=True)
            (source / "file.c").write_text("upstream\n")
            subprocess.run(["git", "-C", str(source), "add", "file.c"], check=True)
            subprocess.run(["git", "-C", str(source), "commit", "-qm", "upstream"], check=True)
            before = runner._outputs([source], "sources")
            (source / "file.c").write_text("patched\n")
            after = runner._outputs([source], "sources")
            self.assertEqual(before, after)
            patch_state = runner._outputs([source], "patches")
            self.assertNotEqual(before, patch_state)

    def test_unchanged_output_does_not_force_downstream_rebuild(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            one, two = workspace / "one.bin", workspace / "two.bin"
            runner.plan = [("one", [("fake", {})], ["one.bin"], [one]),
                           ("two", [("fake", {})], ["two.bin"], [two])]
            runner._preflight = lambda: None
            generation = {"one": 1}
            calls = []

            def fake_inputs(name, deps):
                return {"stage": name, "generation": generation.get(name, 1), "dependencies": deps}

            def fake_run(name, _commands, expected):
                calls.append(name)
                out = workspace / expected[0]
                out.parent.mkdir(parents=True, exist_ok=True)
                out.write_text(name + " stable")

            runner._inputs = fake_inputs
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            first_manifest = json.loads((workspace / "build-manifest.json").read_text())
            self.assertTrue(first_manifest["stages"][0]["duration_seconds"] >= 0)
            generation["one"] = 2
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two", "one"])
            final = json.loads((workspace / "build-manifest.json").read_text())
            self.assertEqual([stage["status"] for stage in final["stages"]], ["built", "resumed"])
            self.assertGreaterEqual(final["summed_stage_build_duration_seconds"], 0)


if __name__ == "__main__":
    unittest.main()
