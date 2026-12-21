import json
import os
import pathlib
import sqlite3
import tempfile
import unittest

import sessions


class SessionsTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = pathlib.Path(tmp.name)

    def db(self, name, *statements):
        path = self.dir / name
        db = sqlite3.connect(path)
        for sql, args in statements:
            db.execute(sql, args)
        db.commit()
        db.close()
        return path

    def test_t3_maps_the_native_session_to_the_thread_title(self):
        ref = json.dumps({"nativeThreadRef": {"nativeId": "s1"}})
        path = self.db(
            "t3",
            ("create table orchestration_v2_projection_threads (thread_id, title)", ()),
            ("create table orchestration_v2_projection_provider_threads (thread_id, payload_json, updated_at)", ()),
            ("insert into orchestration_v2_projection_threads values ('t', 'My thread')", ()),
            ("insert into orchestration_v2_projection_provider_threads values ('t', ?, '2026-01-02T00:00:00Z')", (ref,)),
            ("insert into orchestration_v2_projection_provider_threads values ('t', '{}', '2026-01-02T00:00:00Z')", ()),
        )
        self.assertEqual(sessions.t3(path, 0), {"s1": ("My thread", "t3")})
        self.assertEqual(sessions.t3(path, 4102444800), {})

    def test_opencode_labels_by_directory(self):
        path = self.db(
            "oc",
            ("create table session_v2 (id, title, directory, time_updated)", ()),
            ("insert into session_v2 values ('a', 'A', '/w/repo-1', 5000)", ()),
            ("insert into session_v2 values ('b', null, '/work', 5000)", ()),
            ("insert into session_v2 values ('old', 'Old', '/w', 1000)", ()),
        )
        self.assertEqual(sessions.opencode(path, 2, {"/w": "factory"}), {"a": ("A", "factory"), "b": ("", "cli")})

    def test_claude_uses_the_last_title_and_rereads_changed_files(self):
        (self.dir / "p").mkdir()
        path, cache = self.dir / "p/s1.jsonl", self.dir / "cache/c.json"
        path.write_text('{"type":"user"}\n{"type":"custom-title","customTitle":"One"}\nnot json -title"\n')
        self.assertEqual(sessions.claude(self.dir, 0, cache), {"s1": ("One", "cli")})
        with open(path, "a") as f:
            f.write('{"type":"custom-title","customTitle":"Two"}\n')
        self.assertEqual(sessions.claude(self.dir, 0, cache), {"s1": ("Two", "cli")})
        self.assertEqual(sessions.claude(self.dir, 0, cache), {"s1": ("Two", "cli")})
        self.assertEqual(sessions.claude(self.dir, os.stat(path).st_mtime + 1, cache), {})


if __name__ == "__main__":
    unittest.main()
