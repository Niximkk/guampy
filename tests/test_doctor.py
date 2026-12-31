import importlib.util
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("guamp_doctor", ROOT / "scripts/doctor.py")
doctor = importlib.util.module_from_spec(spec)
assert spec and spec.loader
spec.loader.exec_module(doctor)


class CgroupDiagnosticsTests(unittest.TestCase):
    def test_hybrid_layout_is_supported_only_with_required_controller_evidence(self):
        result = doctor.classify_cgroup_layout(
            "rw,cpu,cpuacct;rw,memory;rw,cpuset;rw,blkio;rw,devices;rw,freezer",
            "cpu cpuset io memory pids", 1)
        self.assertEqual(result["status"], "supported")
        self.assertEqual(result["missing_required_controllers"], [])

    def test_missing_required_controller_is_unsupported(self):
        result = doctor.classify_cgroup_layout(
            "rw,cpu,cpuacct;rw,memory;rw,blkio;rw,devices;rw,freezer", "cpu memory", 1)
        self.assertEqual(result["status"], "unsupported")
        self.assertIn("cpuset", result["missing_required_controllers"])
        self.assertIn("cgroup2:pids", result["missing_required_controllers"])

    def test_unavailable_observations_remain_unknown(self):
        result = doctor.classify_cgroup_layout(None, None, None)
        self.assertEqual(result["status"], "unknown")

    def test_absent_cgroup2_mount_is_not_reported_supported(self):
        result = doctor.classify_cgroup_layout(
            "rw,cpu,cpuacct;rw,memory;rw,cpuset;rw,blkio;rw,devices;rw,freezer",
            "pids", 0)
        self.assertEqual(result["status"], "unsupported")


if __name__ == "__main__":
    unittest.main()
