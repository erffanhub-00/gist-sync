import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from harness import temp_dir  # noqa: E402

from gist_sync.config import expand_folder
from gist_sync.github import _parse_gist_items, folder_name_for_gist
from gist_sync.gitutil import last_line
from gist_sync.local import unlinked_folders
from gist_sync.model import loose_root_files


class FolderNameTests(unittest.TestCase):
    def test_single_file(self):
        gist = {"id": "a" * 32, "files": ["my-guide.md"]}
        self.assertEqual(folder_name_for_gist(gist), "my-guide")

    def test_bilingual_pair_uses_shared_base(self):
        gist = {
            "id": "b" * 32,
            "files": ["docker-guide-en.md", "docker-guide-fa.md"],
        }
        self.assertEqual(folder_name_for_gist(gist), "docker-guide")

    def test_no_files_falls_back_to_id(self):
        gist = {"id": "c" * 32, "files": []}
        self.assertEqual(folder_name_for_gist(gist), "c" * 32)


class ParseGistItemsTests(unittest.TestCase):
    def test_api_shape(self):
        data = [{
            "id": "1",
            "description": "d",
            "files": {"b.md": {}, "a.md": {}},
            "public": False,
        }]
        self.assertEqual(
            _parse_gist_items(data),
            [{
                "id": "1",
                "description": "d",
                "files": ["a.md", "b.md"],
                "public": False,
            }],
        )

    def test_list_shape_and_bad_items_skipped(self):
        data = [
            {
                "id": "2",
                "description": None,
                "files": [{"filename": "x.md"}, {}],
            },
            {"no": "id"},
            "junk",
        ]
        self.assertEqual(
            _parse_gist_items(data),
            [{"id": "2", "description": "", "files": ["x.md"], "public": None}],
        )

    def test_non_list_rejected(self):
        self.assertIsNone(_parse_gist_items({"id": "1"}))


class LocalScanTests(unittest.TestCase):
    def test_root_scan_ignores_hidden_and_linked_folders(self):
        with temp_dir() as tmp:
            root = Path(tmp)
            (root / "note.md").write_text("x", encoding="utf-8")
            (root / ".hidden.md").write_text("x", encoding="utf-8")
            folder = root / "pair"
            folder.mkdir()
            (folder / "pair-fa.md").write_text("x", encoding="utf-8")
            gist = root / "existing"
            (gist / ".git").mkdir(parents=True)
            (gist / "existing-fa.md").write_text("x", encoding="utf-8")
            self.assertEqual(
                [path.name for path in loose_root_files(root)], ["note.md"]
            )
            self.assertEqual(
                [path.name for path in unlinked_folders(root)], ["pair"]
            )


class MiscTests(unittest.TestCase):
    def test_expand_folder_strips_and_absolutizes(self):
        self.assertTrue(expand_folder("  relative/path  ").is_absolute())

    def test_last_line(self):
        self.assertEqual(last_line("hint\nfatal: boom\n"), "fatal: boom")
        self.assertEqual(last_line("one\ntwo\n"), "one")
        self.assertEqual(last_line(""), "")


if __name__ == "__main__":
    unittest.main()
