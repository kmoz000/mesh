#!/usr/bin/env python3
"""Pure CLI regression for the disposable localhost SSH fixture."""
import importlib.util
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

source = Path(__file__).with_name("test_t2_matched_service_grouped_transport_vm.py")
spec = importlib.util.spec_from_file_location("grouped_transport", source)
assert spec and spec.loader
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class CliTests(unittest.TestCase):
    def test_success_stays_exit_zero(self):
        with patch.object(module, "main", return_value=0):
            self.assertEqual(module.cli(), 0)

    def test_failure_is_inconclusive_and_nonzero(self):
        with TemporaryDirectory() as temp, \
             patch.object(module, "ARTIFACT", Path(temp)), \
             patch.object(module, "main", side_effect=RuntimeError("fault")), \
             patch.object(module, "remote", side_effect=OSError("offline")):
            self.assertEqual(module.cli(), 2)
            self.assertIn("inconclusive", (Path(temp) / "failure.txt").read_text())


if __name__ == "__main__":
    unittest.main()
