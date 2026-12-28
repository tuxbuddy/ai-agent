#!/usr/bin/env python3
"""Fail when a relative Markdown link points at a missing repository path."""

import re
import sys
from pathlib import Path
from urllib.parse import unquote


ROOT = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else Path(__file__).resolve().parent.parent
LINK = re.compile(r"\]\(([^)\s]+)\)")


def markdown_files():
    for path in sorted(ROOT.rglob("*.md")):
        if not any(part in {".git", "node_modules"} for part in path.parts):
            yield path


def without_fences(text):
    lines = []
    fenced = False
    for line in text.splitlines():
        if line.lstrip().startswith("```"):
            fenced = not fenced
            continue
        if not fenced:
            lines.append(line)
    return "\n".join(lines)


def main():
    errors = []
    checked = 0
    for path in markdown_files():
        checked += 1
        text = without_fences(path.read_text(encoding="utf-8"))
        for target in LINK.findall(text):
            target = target.strip("<>")
            if target.startswith(("http://", "https://", "mailto:", "#", "//")):
                continue
            path_only = unquote(target.split("#", 1)[0].split("?", 1)[0])
            if not path_only:
                continue
            if path_only.startswith("/"):
                resolved = ROOT / path_only.lstrip("/")
            else:
                resolved = path.parent / path_only
            if not resolved.exists():
                shown = resolved.relative_to(ROOT) if resolved.is_relative_to(ROOT) else resolved
                errors.append(f"{path.relative_to(ROOT)}: missing relative link {target!r} -> {shown}")

    if errors:
        print(f"markdown link check failed: {len(errors)} broken link(s)")
        for error in errors:
            print(f"  - {error}")
        return 1
    print(f"markdown relative links OK ({checked} files)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
