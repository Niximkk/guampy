import importlib.util
import contextlib
import io
import json
import os
import signal
import subprocess
import sys
import tempfile
import time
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
            stage_runs = []
            runner._run = lambda *args: stage_runs.append(args)
            with mock.patch.object(build_all.subprocess, "run", return_value=response) as preflight:
                with self.assertRaisesRegex(ValueError, "host preflight blockers: missing host command: make"):
                    runner.execute()
            self.assertFalse(workspace.exists())
            self.assertEqual(stage_runs, [])
            self.assertIn("--full-build", preflight.call_args.args[0])

    def test_preflight_distinguishes_general_and_full_build_dependencies(self):
        import importlib.util
        module_spec = importlib.util.spec_from_file_location("guamp_preflight", ROOT / "scripts/preflight.py")
        preflight = importlib.util.module_from_spec(module_spec)
        module_spec.loader.exec_module(preflight)
        original_argv = sys.argv
        try:
            with mock.patch.object(preflight.shutil, "which", side_effect=lambda name: None if name in ("autoconf", "autoreconf") else f"/mock/{name}"):
                with mock.patch.object(sys, "argv", ["preflight", "--json"]), contextlib.redirect_stdout(io.StringIO()) as output:
                    self.assertEqual(preflight.main(), 0)
                self.assertEqual(json.loads(output.getvalue())["mode"], "general")
                with mock.patch.object(sys, "argv", ["preflight", "--json", "--full-build"]), contextlib.redirect_stdout(io.StringIO()) as output:
                    self.assertEqual(preflight.main(), 3)
                report = json.loads(output.getvalue())
                self.assertEqual(report["status"], "blocked")
                self.assertTrue(any("autoconf" in item and "autoreconf" in item for item in report["blockers"]))
                self.assertIn("autoreconf", report["commands"])
                self.assertIn("m4", report["commands"])
        finally:
            sys.argv = original_argv

    def test_full_build_preflight_checks_header_packages(self):
        import importlib.util
        module_spec = importlib.util.spec_from_file_location("guamp_preflight_headers", ROOT / "scripts/preflight.py")
        preflight = importlib.util.module_from_spec(module_spec)
        module_spec.loader.exec_module(preflight)
        original_argv = sys.argv
        original_is_file = Path.is_file
        try:
            with mock.patch.object(preflight.shutil, "which", side_effect=lambda name: f"/mock/{name}"), \
                 mock.patch.object(Path, "is_file", lambda path: False if str(path) == "/usr/include/libelf.h" else original_is_file(path)), \
                 mock.patch.object(sys, "argv", ["preflight", "--json", "--full-build"]), \
                 contextlib.redirect_stdout(io.StringIO()) as output:
                self.assertEqual(preflight.main(), 3)
            self.assertTrue(any("libelf-dev" in item for item in json.loads(output.getvalue())["blockers"]))
        finally:
            sys.argv = original_argv

    def test_build_preflight_requires_pinned_source_fetch_tools(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            config = self.config(root, workspace)
            raw = json.loads(config.read_text()); raw["download_toolchains"] = True
            boot, matrix = root / "boot.img", root / "matrix.xml"
            boot.write_bytes(b"private test boot"); matrix.write_text("<matrix />\n")
            raw["private_inputs"]["base_boot"] = str(boot)
            raw["private_inputs"]["vintf_matrix"] = str(matrix)
            config.write_text(json.dumps(raw))
            cfg, resolved = build_all.load_config(config)
            runner = build_all.Orchestrator(cfg, resolved, False)
            response = SimpleNamespace(returncode=3, stdout=json.dumps({"blockers": ["Missing full-build prerequisites: curl"]}), stderr="")
            with mock.patch.object(build_all.subprocess, "run", return_value=response) as preflight:
                with self.assertRaisesRegex(ValueError, "curl"):
                    runner._preflight()
            self.assertIn("--full-build", preflight.call_args.args[0])
            self.assertNotIn("--download", preflight.call_args.args[0])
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

    def test_mode_only_change_invalidates_stage_and_downstream(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            one, two = workspace / "one.bin", workspace / "two.bin"
            runner.plan = [("one", [("fake", {})], ["one.bin"], [one]),
                           ("two", [("fake", {})], ["two.bin"], [two])]
            runner._preflight = lambda: None
            calls = []
            def fake_run(name, _commands, expected):
                calls.append(name); out = workspace / expected[0]
                out.parent.mkdir(parents=True, exist_ok=True); out.write_text(name)
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(json.loads((workspace / ".guampy/stages/one.json").read_text())["schema_version"], 2)
            one.chmod(0o755)
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(calls, ["one", "two", "one", "two"])
            self.assertTrue(list((workspace / ".guampy/stale").rglob("one.bin")))

    def test_missing_artifact_rebuilds_its_stage(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            artifact = workspace / "artifact.bin"
            runner.plan = [("one", [("fake", {})], ["artifact.bin"], [artifact])]
            runner._preflight = lambda: None; calls = []
            def fake_run(_name, _commands, expected):
                calls.append(1); (workspace / expected[0]).write_bytes(b"complete")
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            artifact.unlink()
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 2)
            self.assertEqual(artifact.read_bytes(), b"complete")

    def test_directory_mode_change_invalidates_stage(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            out = workspace / "out"
            runner.plan = [("one", [("fake", {})], ["out"], [out])]
            runner._preflight = lambda: None; calls = []
            def fake_run(_name, _commands, _expected):
                calls.append(1); out.mkdir(); (out / "file").write_text("data")
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            out.chmod(0o700)
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 2)

    def test_symlink_change_invalidates_stage(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            target_a, target_b = root / "a", root / "b"
            target_a.write_text("a"); target_b.write_text("b")
            link = workspace / "link"
            runner.plan = [("one", [("fake", {})], ["link"], [link])]
            runner._preflight = lambda: None; calls = []
            def fake_run(_name, _commands, _expected):
                calls.append(1); link.symlink_to(target_a)
            runner._run = fake_run
            workspace.mkdir(); link.symlink_to(target_a)
            self.assertEqual(runner._outputs([link])["link"]["kind"], "symlink")
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 1)
            link.unlink(); link.symlink_to(target_b)
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 2)
            self.assertEqual(link.resolve(), target_a)
            link.unlink(); link.symlink_to(root / "missing")
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 3)
            self.assertTrue(list((workspace / ".guampy/stale").rglob("link")))

    def test_v1_manifest_is_explicitly_revalidated_and_upgraded(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            artifact = workspace / "artifact.bin"
            runner.plan = [("one", [("fake", {})], ["artifact.bin"], [artifact])]
            runner._preflight = lambda: None; calls = []
            def fake_run(_name, _commands, expected):
                calls.append(1); (workspace / expected[0]).write_bytes(b"valid")
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            manifest_path = workspace / ".guampy/stages/one.json"
            manifest = json.loads(manifest_path.read_text())
            manifest["schema_version"] = 1
            manifest["outputs"] = runner._legacy_outputs([artifact], "one")
            manifest_path.write_text(json.dumps(manifest))
            with contextlib.redirect_stdout(io.StringIO()) as output: runner.execute()
            self.assertIn("migrated-v1", output.getvalue())
            self.assertEqual(len(calls), 1)
            self.assertEqual(json.loads(manifest_path.read_text())["schema_version"], 2)
            manifest = json.loads(manifest_path.read_text())
            manifest["schema_version"] = 1
            manifest["outputs"] = runner._legacy_outputs([artifact], "one")
            manifest_path.write_text(json.dumps(manifest))
            artifact.write_bytes(b"tampered")
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            self.assertEqual(len(calls), 2)
            self.assertEqual(artifact.read_bytes(), b"valid")

    def test_v1_cache_with_missing_executable_mode_is_rebuilt(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            executable = workspace / "guamp-netd"
            runner.plan = [("network-daemon", [("fake", {})], ["guamp-netd"], [executable])]
            runner._preflight = lambda: None; calls = []
            def fake_run(_name, _commands, _expected):
                calls.append(1); executable.write_bytes(b"binary"); executable.chmod(0o755)
            runner._run = fake_run
            with contextlib.redirect_stdout(io.StringIO()): runner.execute()
            manifest_path = workspace / ".guampy/stages/network-daemon.json"
            manifest = json.loads(manifest_path.read_text())
            manifest["schema_version"] = 1
            manifest["outputs"] = runner._legacy_outputs([executable], "network-daemon")
            manifest_path.write_text(json.dumps(manifest))
            executable.chmod(0o644)
            with contextlib.redirect_stdout(io.StringIO()) as output: runner.execute()
            self.assertNotIn("migrated-v1", output.getvalue())
            self.assertEqual(len(calls), 2)
            self.assertTrue(os.access(executable, os.X_OK))

    def test_v1_kernel_cache_without_signer_assets_is_not_migrated(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"
            cfg, resolved = build_all.load_config(self.config(root, workspace))
            runner = build_all.Orchestrator(cfg, resolved, False)
            kernel = workspace / "kernel"
            signed = kernel / "vendor-modules-signed"
            signed.mkdir(parents=True)
            (signed / "example.ko").write_bytes(b"signed module placeholder")
            self.assertFalse(runner._legacy_modes_valid("kernel-modules", [kernel]))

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
            self.assertEqual(calls, ["one", "two", "one", "two"])
            final = json.loads((workspace / "build-manifest.json").read_text())
            self.assertEqual([stage["status"] for stage in final["stages"]], ["built", "built"])
            self.assertGreaterEqual(final["summed_stage_build_duration_seconds"], 0)

    def test_real_subprocess_interrupt_terminates_child_and_resumes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); workspace = root / "work"; config = self.config(root, workspace)
            marker = root / "child-state"
            worker = ROOT / "tests/build_interrupt_worker.py"
            env = os.environ.copy(); env["PYTHONDONTWRITEBYTECODE"] = "1"
            first = subprocess.Popen([sys.executable, str(worker), str(config), str(marker)],
                                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                     text=True, env=env, start_new_session=True)
            deadline = time.monotonic() + 10
            while time.monotonic() < deadline:
                if marker.exists() and marker.read_text() == "started": break
                if first.poll() is not None: break
                time.sleep(.05)
            if not (marker.exists() and marker.read_text() == "started"):
                partial_output = first.communicate(timeout=1)[0]
                self.fail(f"child did not start; worker returned {first.returncode}: {partial_output}")
            os.kill(first.pid, signal.SIGINT)
            output = first.communicate(timeout=15)[0]
            self.assertEqual(first.returncode, 130, output)
            self.assertEqual(marker.read_text(), "interrupted")
            self.assertTrue((workspace / ".guampy/stages/one.json").is_file())
            self.assertFalse((workspace / ".guampy/stages/two.json").exists())
            self.assertEqual((workspace / "two.bin").read_bytes(), b"partial")
            second = subprocess.run([sys.executable, str(worker), str(config), str(marker)],
                                    capture_output=True, text=True, env=env, timeout=15)
            self.assertEqual(second.returncode, 0, second.stdout + second.stderr)
            self.assertIn("one: resumed", second.stdout)
            self.assertEqual((workspace / "two.bin").read_bytes(), b"two")
            self.assertTrue((workspace / ".guampy/stages/two.json").is_file())


if __name__ == "__main__":
    unittest.main()
