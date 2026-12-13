#!/usr/bin/env python3
"""Check that relative links and image references in Markdown resolve.

Scans README.md and docs/**/*.md for [text](path) / ![alt](path) references
whose target is relative, and verifies the target file exists (and, for
in-page #anchors in README.md, that the heading exists).

Exit code 1 with a report when anything is broken. Used by CI (`docs` job)
and locally via `make check-docs`.
"""
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LINK_RE = re.compile(r"\[[^\]]*\]\(([^)\s]+)\)")
HEADING_RE = re.compile(r"^#{1,6}\s+(.*)", re.M)


def anchorize(heading: str) -> str:
    return re.sub(r"[^a-z0-9 -]", "", heading.lower()).replace(" ", "-")


def md_files():
    out = []
    for base in [ROOT]:
        for name in ["README.md"]:
            out.append(os.path.join(base, name))
    docs = os.path.join(ROOT, "docs")
    for dirpath, _, files in os.walk(docs):
        for f in files:
            if f.endswith(".md"):
                out.append(os.path.join(dirpath, f))
    out.append(os.path.join(ROOT, "CHANGELOG.md"))
    out.append(os.path.join(ROOT, "CONTRIBUTING.md"))
    return sorted(set(out))


def main() -> int:
    problems = []
    checked = 0
    for path in md_files():
        if not os.path.exists(path):
            continue
        text = open(path, encoding="utf-8").read()
        anchors = {anchorize(h) for h in HEADING_RE.findall(text)}
        for target in LINK_RE.findall(text):
            if target.startswith(("http://", "https://", "mailto:")):
                continue
            checked += 1
            file_part, _, anchor = target.partition("#")
            if file_part:
                resolved = os.path.normpath(os.path.join(os.path.dirname(path), file_part))
                if not os.path.exists(resolved):
                    problems.append(f"{os.path.relpath(path, ROOT)}: missing target {target}")
                    continue
                if anchor and resolved.endswith(".md") and os.path.exists(resolved):
                    other = open(resolved, encoding="utf-8").read()
                    other_anchors = {anchorize(h) for h in HEADING_RE.findall(other)}
                    if anchor not in other_anchors:
                        problems.append(f"{os.path.relpath(path, ROOT)}: bad anchor {target}")
            elif anchor and anchor not in anchors:
                problems.append(f"{os.path.relpath(path, ROOT)}: bad in-page anchor {target}")
    print(f"checked {checked} relative links")
    if problems:
        print("BROKEN LINKS:")
        for p in problems:
            print(" -", p)
        return 1
    print("all links OK")
    return 0


if __name__ == "__main__":
    sys.exit(main())
