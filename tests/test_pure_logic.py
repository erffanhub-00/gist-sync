import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

from gist_sync.config import expand_folder
from gist_sync.github import _parse_gist_items, folder_name_for_gist
from gist_sync.gitutil import last_line
from gist_sync.local import loose_files, loose_folders


class FolderNameTests(unittest.TestCase):
    def test_single_file(self):
        gist = {"id": "a" * 32, "files": ["my-guide.md"]}
        self.assertEqual(folder_name_for_gist(gist), "my-guide")

    def test_bilingual_pair_uses_common_prefix(self):
        gist = {"id": "b" * 32, "files": ["docker-cheatsheet-en.md", "docker-cheatsheet-fa.md"]}
        self.assertEqual(folder_name_for_gist(gist), "docker-cheatsheet")

    def test_no_files_falls_back_to_id(self):
        gist = {"id": "c" * 32, "files": []}
        self.assertEqual(folder_name_for_gist(gist), "c" * 32)


class ParseGistItemsTests(unittest.TestCase):
    def test_api_shape(self):
        data = [{"id": "1", "description": "d", "files": {"b.md": {}, "a.md": {}}}]
        self.assertEqual(_parse_gist_items(data), [{"id": "1", "description": "d", "files": ["a.md", "b.md"]}])

    def test_list_shape_and_bad_items_skipped(self):
        data = [{"id": "2", "description": None, "files": [{"filename": "x.md"}, {}]}, {"no": "id"}, "junk"]
        self.assertEqual(_parse_gist_items(data), [{"id": "2", "description": "", "files": ["x.md"]}])

    def test_non_list_rejected(self):
        self.assertIsNone(_parse_gist_items({"id": "1"}))


class LocalScanTests(unittest.TestCase):
    def test_loose_files_and_folders_ignore_hidden_and_gists(self):
        with TemporaryDirectory() as tmp:
            base = Path(tmp)
            (base / "note.md").write_text("x")
            (base / ".hidden.md").write_text("x")
            folder = base / "pair"
            folder.mkdir(); (folder / "a.md").write_text("x")
            gist = base / "existing"
            (gist / ".git").mkdir(parents=True); (gist / "a.md").write_text("x")
            self.assertEqual([p.name for p in loose_files(base)], ["note.md"])
            self.assertEqual([p.name for p, _ in loose_folders(base)], ["pair"])


class MiscTests(unittest.TestCase):
    def test_expand_folder_strips_and_absolutizes(self):
        self.assertTrue(expand_folder("  relative/path  ").is_absolute())

    def test_last_line(self):
        self.assertEqual(last_line("hint\nfatal: boom\n"), "fatal: boom")
        self.assertEqual(last_line("one\ntwo\n"), "one")
        self.assertEqual(last_line(""), "")


if __name__ == "__main__":
    unittest.main()
