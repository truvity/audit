"""The proof of a requirement row: a row of audit with status done is named by a test, or names the file of another proof,
or is in the list of rows without a proof. check.py calls check(); test_proofs.py tests it."""

import re

ROWS = "docs/requirements/audit.yaml"
UNPROVEN = "docs/requirements/unproven.yaml"

VERIFIES = re.compile(r"^\s*//[/!]?\s*verifies:(.*)$")
ROW_ID = re.compile(r"\bREQ-AUDIT-\d+\b")


def comments(text):
    """(line number, ids, whether the line is test code of a Rust file by a cfg(test) above it) of each verifies comment."""
    cfg_test = False
    for n, line in enumerate(text.split("\n"), 1):
        if line.strip() == "#[cfg(test)]":
            cfg_test = True
        m = VERIFIES.match(line)
        if m:
            yield n, ROW_ID.findall(m.group(1)), cfg_test


def is_test(path, below_cfg_test):
    """Whether a verifies comment at this place is in test code."""
    if path.endswith("_test.go"):
        return True
    if not path.endswith(".rs"):
        return False
    *dirs, name = path.split("/")
    return "tests" in dirs or name == "tests.rs" or name.endswith("_tests.rs") or below_cfg_test


def check(rows, unproven, sources, file_exists):
    """The problems, as (path, message). rows are the requirement rows, unproven the entries of the list, sources the text of
    every Go and Rust file by its path in the repository, and file_exists says whether a path is a file of the repository."""
    problems = []
    known = {r.get("id"): r for r in rows}

    tested = set()
    for path, text in sorted(sources.items()):
        for n, ids, below_cfg_test in comments(text):
            for rid in ids:
                if rid not in known:
                    problems.append((path, f"line {n}: verifies names {rid}, which is no row of {ROWS}"))
                elif is_test(path, below_cfg_test):
                    tested.add(rid)

    other = set()
    for r in rows:
        for v in r.get("verification") or []:
            name = v.get("file")
            if name is None:
                continue
            if str(name).endswith((".go", ".rs")):
                problems.append((ROWS, f"{r.get('id')}: file {name}: a Go or Rust test names its row in a `verifies:` comment"))
            elif not file_exists(str(name)):
                problems.append((ROWS, f"{r.get('id')}: the proof file does not exist: {name}"))
            else:
                other.add(r.get("id"))
    proven = tested | other

    listed = set()
    for e in unproven:
        rid = e.get("id") if isinstance(e, dict) else None
        if rid not in known:
            problems.append((UNPROVEN, f"{rid}: no such row in {ROWS}; remove the entry"))
            continue
        if rid in listed:
            problems.append((UNPROVEN, f"{rid}: listed twice"))
        listed.add(rid)
        if not str(e.get("reason") or "").strip():
            problems.append((UNPROVEN, f"{rid}: an entry needs a reason"))
        if known[rid].get("status") != "done":
            problems.append((UNPROVEN, f"{rid}: the row is not done any more; remove the entry"))
        elif rid in proven:
            problems.append((UNPROVEN, f"{rid}: the row has a proof now; remove the entry"))

    for r in rows:
        rid = r.get("id")
        # A row that stays in sluis is proven there: its `link` names the row, and check.py requires it.
        if r.get("status") != "done" or r.get("owner") == "sluis" or rid in proven or rid in listed:
            continue
        problems.append((ROWS, f"{rid}: status is done and nothing proves it: add a `verifies: {rid}` comment to a test that "
                               "proves it, or `file:` to a verification of the row (a proof that is not a Go or Rust test), "
                               "or set the status to partial"))
    return problems
