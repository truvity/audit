#!/usr/bin/env python3
"""The tests of proofs.py:  python3 .github/scripts/test_proofs.py"""

import unittest

import proofs

ID = "REQ-AUDIT-001"


def row(status="done", owner="audit", **verification):
    return {"id": ID, "status": status, "owner": owner, "verification": [{"kind": "integration-test", **verification}]}


def check(rows, unproven=(), sources=None, files=()):
    return [msg for _, msg in proofs.check(rows, list(unproven), sources or {}, lambda name: name in files)]


def comment(rid=ID):
    return f"// verifies: {rid}\n"


ENTRY = {"id": ID, "reason": "no test yet"}


class Proofs(unittest.TestCase):
    def assert_one(self, problems, text):
        self.assertEqual(len(problems), 1, problems)
        self.assertIn(text, problems[0])

    def test_a_done_row_without_a_proof_fails(self):
        self.assert_one(check([row()]), f"{ID}: status is done and nothing proves it")

    def test_a_row_that_is_not_done_needs_no_proof(self):
        for status in ("partial", "planned", "withdrawn"):
            self.assertEqual(check([row(status=status)]), [])

    def test_a_row_of_sluis_needs_no_proof_here(self):
        self.assertEqual(check([row(owner="sluis")]), [])

    def test_a_go_or_rust_test_proves_a_row(self):
        for path, text in {
            "a/x_test.go": comment(),
            "a/tests/emit.rs": "/// " + comment()[3:],
            "a/src/usage_tests.rs": comment(),
            "a/src/record.rs": "#[cfg(test)]\nmod t {\n    " + comment(),
        }.items():
            self.assertEqual(check([row()], sources={path: text}), [], path)

    def test_a_comment_outside_test_code_proves_nothing(self):
        for path in ("a/x.go", "a/src/lib.rs"):
            self.assert_one(check([row()], sources={path: comment()}), "nothing proves it")

    def test_a_mention_that_is_no_verifies_comment_proves_nothing(self):
        self.assert_one(check([row()], sources={"a/x_test.go": f"// {ID}: a note\n"}), "nothing proves it")

    def test_a_comment_naming_an_unknown_id_fails(self):
        for path in ("a/x_test.go", "a/x.go"):
            problems = check([row(status="planned")], sources={path: comment("REQ-AUDIT-999")})
            self.assert_one(problems, "line 1: verifies names REQ-AUDIT-999, which is no row")

    def test_an_id_of_another_list_is_left_alone(self):
        self.assertEqual(check([row()], sources={"a/x_test.go": f"// verifies: REQ-SEC-018, {ID}\n"}), [])

    def test_a_named_file_proves_a_row(self):
        self.assertEqual(check([row(file="tools/x.sh")], files={"tools/x.sh"}), [])

    def test_a_named_file_must_exist(self):
        problems = check([row(status="partial", file="tools/x.sh")])
        self.assert_one(problems, "the proof file does not exist: tools/x.sh")

    def test_a_named_file_may_not_be_go_or_rust(self):
        problems = check([row(status="partial", file="a/x_test.go")], files={"a/x_test.go"})
        self.assert_one(problems, "`verifies:` comment")

    def test_a_listed_row_passes(self):
        self.assertEqual(check([row()], [ENTRY]), [])

    def test_an_entry_of_a_row_with_a_proof_fails(self):
        self.assert_one(check([row()], [ENTRY], {"a/x_test.go": comment()}), "has a proof now")
        self.assert_one(check([row(file="x.sh")], [ENTRY], files={"x.sh"}), "has a proof now")

    def test_an_entry_of_a_row_that_is_not_done_fails(self):
        self.assert_one(check([row(status="partial")], [ENTRY]), "not done any more")

    def test_an_entry_needs_a_known_id_a_reason_and_one_place(self):
        self.assert_one(check([row()], [ENTRY, {"id": "REQ-AUDIT-999", "reason": "x"}]), "no such row")
        self.assert_one(check([row()], [{"id": ID}]), "needs a reason")
        self.assert_one(check([row()], [ENTRY, ENTRY]), "listed twice")


if __name__ == "__main__":
    unittest.main()
