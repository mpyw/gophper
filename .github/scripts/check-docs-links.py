#!/usr/bin/env python3
"""Check the links of docs/*.md, without building the site.

Each docs page becomes a site page beside the README's pages, so none can be in
a subfolder, and a relative link may name only another docs page (x.md) or a
README section (../README.md#anchor). A link to any other file, such as an
example, must be a full GitHub URL. MkDocs' strict build fails on such a link
too, but only in the Pages workflow. This runs in well under a second, with the
standard library.

The README's "Documentation" links each page. The site's menu comes from there.

No Markdown file that git tracks has the marker of a merge conflict.

Run: `python3 -I .github/scripts/check-docs-links.py` (the Pages workflow
and `mise docs-build` run it).
"""

from __future__ import annotations

import importlib.util
import re
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[1]
DOCS = REPO / "docs"
REPO_BLOB = "https://github.com/mpyw/gophper/blob/main/"


def _load_build():
    """The site builder, for its fence and inline-code handling."""
    spec = importlib.util.spec_from_file_location("build_docs_site", HERE / "build-docs-site.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


_b = _load_build()

# A Markdown link or image target, a reference definition, or an HTML src/href.
# A definition's target may be on the line after its label.
LINK_RE = re.compile(
    r"""\]\(\s*<?([^)\s>]+)
    |^[ ]{0,3}\[[^\]]+\]:[ \t]*\n?[ \t]*<?(\S+?)>?(?:\s|$)
    |\b(?:src|href)\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s"'=<>`]+))""",
    re.IGNORECASE | re.MULTILINE | re.VERBOSE,
)
SCHEME_RE = re.compile(r"[a-z][a-z0-9+.-]*:", re.IGNORECASE)


def readme_errors(readme: str, pages: set[str]) -> list[str]:
    """Each docs page that the README's "Documentation" doesn't link, or links without there being one."""
    linked = set(_b.doc_nav(readme))
    return [f"README.md: Documentation has no row for docs/{p}" for p in sorted(pages - linked)] + [
        f"README.md: Documentation has a row for docs/{p}, which doesn't exist" for p in sorted(linked - pages)
    ]


def link_error(target: str, pages: set[str]) -> str | None:
    """Why a docs page may not link to target, or None when it may."""
    if SCHEME_RE.match(target) or target.startswith("#"):
        return None
    path = target.split("#", 1)[0]
    # The site builder rewrites this spelling only, not ./../README.md.
    if path == "../README.md":
        return None
    path = path.removeprefix("./")
    if "/" not in path and path.endswith(".md"):
        return None if path in pages else f"there is no docs/{path}"
    repo_path = Path("docs", path)
    resolved = (REPO / repo_path).resolve()
    if resolved == REPO / "README.md":
        return "write it as ../README.md"
    if REPO in resolved.parents:
        hint = f"use {REPO_BLOB}{resolved.relative_to(REPO).as_posix()}"
    else:
        hint = "use a full URL"
    return f"the site serves only docs pages and README sections: {hint}"


def without_code(text: str) -> str:
    """text with its fenced and inline code blanked, each line kept in place."""
    fences = _b.Fences()
    lines = ("" if fences.is_code(line) else _b.CODE_SPAN_RE.sub(" ", line) for line in text.splitlines())
    return "\n".join(lines)


def page_errors(name: str, text: str, pages: set[str]) -> list[str]:
    """Every problem with the docs page called name, whose text is text."""
    errors: list[str] = []
    prose = without_code(text)
    for m in LINK_RE.finditer(prose):
        target = m.group(m.lastindex)
        why = link_error(target, pages)
        # The groups from the third on are of an HTML src or href.
        if not why and m.lastindex >= 3 and not SCHEME_RE.match(target) and target.split("#", 1)[0].endswith(".md"):
            why = "the site build rewrites only Markdown links: write this one in Markdown, outside HTML"
        if why:
            lineno = prose.count("\n", 0, m.start(m.lastindex)) + 1
            errors.append(f"docs/{name}:{lineno}: {target}: {why}")
    return errors


def docs_errors(docs: Path) -> tuple[int, list[str]]:
    """The number of pages under docs, and every problem with them."""
    files = sorted(docs.rglob("*.md"))
    pages = {f.name for f in files if f.parent == docs}
    errors: list[str] = []
    for f in files:
        name = f.relative_to(docs).as_posix()
        if "/" in name:
            errors.append(f"docs/{name}: the site serves no page in a subfolder: move it to docs/")
        text = f.read_text(encoding="utf-8")
        errors += page_errors(name, text, pages)
    return len(files), errors


def marker_errors(name: str, text: str) -> list[str]:
    """Every marker of a merge conflict in a file."""
    return [
        f"{name}:{number}: a merge conflict isn't resolved"
        for number, line in enumerate(text.splitlines(), 1)
        if re.match(r"(<{7}|>{7}|\|{7}) ", line)
    ]


def tracked_markdown() -> list[str]:
    out = subprocess.run(["git", "ls-files", "*.md"], cwd=REPO, check=True, capture_output=True, text=True)
    return out.stdout.splitlines()


def main() -> int:
    count, errors = docs_errors(DOCS)
    errors += readme_errors((REPO / "README.md").read_text(encoding="utf-8"), {f.name for f in DOCS.glob("*.md")})
    for name in tracked_markdown():
        errors += marker_errors(name, (REPO / name).read_text(encoding="utf-8"))
    for e in errors:
        print(e, file=sys.stderr)
    if errors:
        return 1
    print(f"checked the links of {count} docs pages")
    return 0


if __name__ == "__main__":
    sys.exit(main())
