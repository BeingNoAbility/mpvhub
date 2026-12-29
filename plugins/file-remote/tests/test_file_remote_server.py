import os
import stat
import subprocess
import sys
import tempfile
import types
import unittest
from unittest import mock

SCRIPT_DIR = os.path.abspath(
    os.path.join(os.path.dirname(__file__), "..", "scripts", "mpvhub_file_remote")
)
if SCRIPT_DIR not in sys.path:
    sys.path.insert(0, SCRIPT_DIR)

import file_remote_server as frs  # noqa: E402


class TestWindowsHiddenAndSystemFilter(unittest.TestCase):
    def test_is_win_hidden_or_system_stat_masks_attributes(self):
        hidden_bit = getattr(stat, "FILE_ATTRIBUTE_HIDDEN", 0x2)
        system_bit = getattr(stat, "FILE_ATTRIBUTE_SYSTEM", 0x4)
        with mock.patch.object(frs.os, "name", "nt"):
            self.assertTrue(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=hidden_bit)
                )
            )
            self.assertTrue(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=system_bit)
                )
            )
            self.assertTrue(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=0x16)
                )
            )
            self.assertFalse(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=0x10)
                )
            )
            self.assertFalse(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=0x11)
                )
            )
            self.assertFalse(frs._is_win_hidden_or_system_stat(types.SimpleNamespace()))

        with mock.patch.object(frs.os, "name", "posix"):
            self.assertFalse(
                frs._is_win_hidden_or_system_stat(
                    types.SimpleNamespace(st_file_attributes=0x16)
                )
            )

    @unittest.skipUnless(os.name == "nt", "Windows-only attribute tests")
    def test_temp_dir_hidden_entries_and_direct_probe_blocking(self):
        with tempfile.TemporaryDirectory() as td:
            vis_dir = os.path.join(td, "Anime")
            hid_dir = os.path.join(td, "SecretDir")
            hid_sub = os.path.join(hid_dir, "Season1")
            os.makedirs(vis_dir, exist_ok=True)
            os.makedirs(hid_sub, exist_ok=True)

            vis_file = os.path.join(td, "ep01.mkv")
            hid_file = os.path.join(td, "ep_hidden.mkv")
            hid_nested_file = os.path.join(hid_sub, "ep02.mkv")
            for p in (vis_file, hid_file, hid_nested_file):
                with open(p, "wb") as fh:
                    fh.write(b"dummy-media")

            subprocess.run(["attrib", "+H", hid_dir], check=True)
            subprocess.run(["attrib", "+H", "+S", hid_file], check=True)

            app = frs.FileRemoteApp("", "", td, admin_only=False)
            app.cfg["showHidden"] = False

            # 1) Root browse hides Windows HIDDEN/SYSTEM dir & file, keeps normal entries.
            res = app.browse("", "", "en")
            titles = {item["title"] for item in res["items"]}
            self.assertIn("Anime", titles)
            self.assertIn("ep01.mkv", titles)
            self.assertNotIn("SecretDir", titles)
            self.assertNotIn("ep_hidden.mkv", titles)

            # 2) Direct browse into hidden dir or its child subdir is blocked.
            with self.assertRaisesRegex(ValueError, "directory is not accessible"):
                app.browse("SecretDir", "", "en")
            with self.assertRaisesRegex(ValueError, "directory is not accessible"):
                app.browse("SecretDir/Season1", "", "en")

            # 3) Direct _resolve_allowed_file on hidden file or file under hidden dir is blocked.
            with self.assertRaisesRegex(ValueError, "file is not allowed"):
                app._resolve_allowed_file("ep_hidden.mkv")
            with self.assertRaisesRegex(ValueError, "file is not allowed"):
                app._resolve_allowed_file("SecretDir/Season1/ep02.mkv")

            # Normal visible file resolves cleanly.
            self.assertEqual(
                os.path.normcase(app._resolve_allowed_file("ep01.mkv")),
                os.path.normcase(os.path.realpath(vis_file)),
            )

            # 4) Enabling showHidden exposes hidden entries and allows direct browse/resolve.
            app.cfg["showHidden"] = True
            res_all = app.browse("", "", "en")
            titles_all = {item["title"] for item in res_all["items"]}
            self.assertIn("SecretDir", titles_all)
            self.assertIn("ep_hidden.mkv", titles_all)
            sub_res = app.browse("SecretDir/Season1", "", "en")
            self.assertEqual([i["title"] for i in sub_res["items"]], ["ep02.mkv"])
            self.assertEqual(
                os.path.normcase(app._resolve_allowed_file("SecretDir/Season1/ep02.mkv")),
                os.path.normcase(os.path.realpath(hid_nested_file)),
            )

            # 5) Explicitly setting a HIDDEN folder as rootDir must NOT block browsing inside it
            #    (never check attributes on root itself).
            app_hid_root = frs.FileRemoteApp("", "", hid_dir, admin_only=False)
            app_hid_root.cfg["showHidden"] = False
            hr_res = app_hid_root.browse("", "", "en")
            self.assertEqual([i["title"] for i in hr_res["items"]], ["Season1"])
            self.assertEqual(
                os.path.normcase(app_hid_root._resolve_allowed_file("Season1/ep02.mkv")),
                os.path.normcase(os.path.realpath(hid_nested_file)),
            )

    @unittest.skipUnless(
        os.name == "nt" and os.path.isdir("C:\\"),
        "Requires live Windows C:\\ drive",
    )
    def test_live_windows_c_drive_filtering_and_bypass_probe(self):
        # Verify root C:\ itself carries HIDDEN|SYSTEM (0x16) yet _has_win_hidden_ancestor(C:\, C:\) is False!
        c_root = os.path.realpath("C:\\")
        self.assertTrue(frs._is_win_hidden_or_system_stat(os.lstat(c_root)))
        self.assertFalse(frs._has_win_hidden_ancestor(c_root, c_root))

        app = frs.FileRemoteApp("", "", "C:\\", admin_only=False)
        app.cfg["showHidden"] = False

        res = app.browse("", "", "en")
        self.assertEqual(res["status"], "ready")
        titles = {item["title"] for item in res["items"]}

        # Normal system directories remain visible.
        for normal_dir in ("Users", "Windows"):
            if os.path.isdir(os.path.join(c_root, normal_dir)):
                self.assertIn(normal_dir, titles)

        # Windows hidden/system entries are excluded when showHidden=False.
        hidden_candidates = (
            "$Recycle.Bin",
            "ProgramData",
            "Recovery",
            "System Volume Information",
            "Documents and Settings",
            "pagefile.sys",
        )
        for name in hidden_candidates:
            self.assertNotIn(name, titles)

        # Direct browse & file probe against existing hidden/system dirs are blocked.
        for name in ("$Recycle.Bin", "ProgramData", "Recovery", "System Volume Information"):
            full = os.path.join(c_root, name)
            try:
                os.lstat(full)
            except FileNotFoundError:
                continue
            with self.assertRaisesRegex(ValueError, "directory is not accessible"):
                app.browse(name, "", "en")
            with self.assertRaisesRegex(ValueError, "file is not allowed"):
                app._resolve_allowed_file(f"{name}/probe.mkv")

        # When showHidden=True, hidden directories like ProgramData become visible.
        if os.path.isdir(os.path.join(c_root, "ProgramData")):
            app.cfg["showHidden"] = True
            res_show = app.browse("", "", "en")
            titles_show = {item["title"] for item in res_show["items"]}
            self.assertIn("ProgramData", titles_show)


if __name__ == "__main__":
    unittest.main()
