"""架构依赖门禁脚本自身的回归测试（fail-closed / 禁止逻辑倒置）。"""
from __future__ import annotations

import importlib.util
import tempfile
import unittest
from pathlib import Path


def load_checker():
    path = Path(__file__).with_name("check_architecture.py")
    spec = importlib.util.spec_from_file_location("check_architecture", path)
    mod = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(mod)
    return mod


class GoArchitectureGateTest(unittest.TestCase):
    def setUp(self):
        self.mod = load_checker()
        self._tmp = tempfile.TemporaryDirectory()
        self.root = Path(self._tmp.name) / "internal"
        self.root.mkdir()

    def tearDown(self):
        self._tmp.cleanup()

    def write_go(self, rel: str, imports: list[str]):
        p = self.root / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        body = "\n".join(f'\t_ "base/internal/{i}"' for i in imports)
        content = "package p\n"
        if imports:
            content += f"import (\n{body}\n)\n"
        p.write_text(content, encoding="utf-8")

    def test_logic_importing_gateway_is_blocked(self):
        self.write_go("logic/a.go", ["gateway"])
        self.write_go("gateway/g.go", [])
        violations = self.mod.check_go(self.root)
        self.assertTrue(any("logic" in v and "gateway" in v for v in violations), violations)

    def test_gateway_importing_logic_is_blocked(self):
        self.write_go("gateway/g.go", ["logic"])
        self.write_go("logic/a.go", [])
        violations = self.mod.check_go(self.root)
        self.assertTrue(any("命中禁止规则" in v for v in violations), violations)

    def test_util_importing_business_pkg_is_blocked(self):
        self.write_go("util/u.go", ["model"])
        self.write_go("model/m.go", [])
        violations = self.mod.check_go(self.root)
        self.assertTrue(any("util" in v and "model" in v for v in violations), violations)

    def test_unregistered_package_fails_closed(self):
        self.write_go("brandnew/x.go", [])
        violations = self.mod.check_go(self.root)
        self.assertTrue(any("未在 GO_ALLOWED 登记" in v for v in violations), violations)

    def test_logic_importing_ports_passes(self):
        self.write_go("logic/a.go", ["ports"])
        self.write_go("ports/p.go", [])
        self.assertEqual(self.mod.check_go(self.root), [])

    def test_repository_current_tree_passes(self):
        self.assertEqual(self.mod.check_go(), [])
        web_v, _ = self.mod.check_web()
        self.assertEqual(web_v, [])


if __name__ == "__main__":
    unittest.main()