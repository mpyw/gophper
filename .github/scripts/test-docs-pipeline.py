#!/usr/bin/env python3
"""Unit tests for the docs-site pipeline's fragile pure logic — the splitter's
fence/heading handling, link rewriting, fail-closed guards, and the link
checker's URL resolution.

Run: `python .github/scripts/test-docs-pipeline.py` (used by the Pages workflow). These
guard the behaviors most likely to break — or to wrongly pass — under a
README/docs restructuring.
"""

from __future__ import annotations

import importlib.util
import tempfile
import unittest
from pathlib import Path

_HERE = Path(__file__).resolve().parent


def _load(mod_name: str, filename: str):
    """Load a sibling script by path (their filenames use hyphens, so they can't
    be imported by name)."""
    spec = importlib.util.spec_from_file_location(mod_name, _HERE / filename)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


b = _load("build_docs_site", "build-docs-site.py")
c = _load("check_site_links", "check-site-links.py")
d = _load("check_docs_links", "check-docs-links.py")


def resolve(page: str, url: str, existing: set[str]):
    """Compose the checker's two steps to a final target (or None), ignoring
    externals — the shape the checker uses per link."""
    rel, _frag, external = c.to_out_relpath(page, url)
    if external:
        return "EXTERNAL"
    return c.find_target(rel, existing) if rel is not None else None


class FenceTests(unittest.TestCase):
    def test_h2_inside_fenced_block_is_not_a_split(self):
        readme = "intro\n```sh\n## not a heading\n~~~ inside the ``` fence\n```\n## Real Section\nbody\n"
        errors: list[str] = []
        pages, anchor_page, _dups = b.build_readme_pages(readme, errors.append)
        self.assertEqual([n for n, *_ in pages], ["index.md", "real-section.md"])
        self.assertIn("real-section", anchor_page)
        self.assertNotIn("not-a-heading", anchor_page)
        self.assertEqual(errors, [])

    def test_unclosed_fence_is_an_error(self):
        errors: list[str] = []
        b.build_readme_pages("## A\n```\nnever closed\n## B\nx\n", errors.append)
        self.assertTrue(any("unclosed code fence" in e for e in errors))

    def test_mismatched_fence_marker_does_not_close(self):
        fences = b.Fences()
        self.assertTrue(fences.is_code("```"))
        self.assertTrue(fences.is_code("~~~"))  # tildes do NOT close a ``` fence
        self.assertTrue(fences.is_code("## still code"))
        self.assertTrue(fences.is_code("```"))  # real close
        self.assertFalse(fences.is_code("## now a heading"))


class NavGroupTests(unittest.TestCase):
    def _groups(self, readme: str):
        errors: list[str] = []
        pages, _amap, _dups = b.build_readme_pages(readme, errors.append)
        self.assertEqual(errors, [])
        return [(name, group) for name, _title, _body, group in pages]

    def test_marker_groups_following_sections_and_is_stripped(self):
        readme = "intro\n<!-- nav-group: Basic Usage -->\n## Using CLI\nbody\n## Using TUI\nmore\n"
        errors: list[str] = []
        pages, _amap, _dups = b.build_readme_pages(readme, errors.append)
        by_name = {name: (group, "".join(body)) for name, _t, body, group in pages}
        self.assertIsNone(by_name["index.md"][0])
        self.assertEqual(by_name["using-cli.md"][0], "Basic Usage")
        self.assertEqual(by_name["using-tui.md"][0], "Basic Usage")
        # The comment marker does not leak into any page body.
        self.assertNotIn("nav-group", by_name["index.md"][1])

    def test_none_marker_returns_to_top_level(self):
        readme = "<!-- nav-group: G -->\n## A\nx\n<!-- nav-group: none -->\n## B\ny\n"
        self.assertEqual(self._groups(readme), [("index.md", None), ("a.md", "G"), ("b.md", None)])

    def test_marker_inside_fence_is_ignored(self):
        readme = "## A\n```\n<!-- nav-group: G -->\n```\n## B\ny\n"
        self.assertEqual(self._groups(readme), [("index.md", None), ("a.md", None), ("b.md", None)])

    def test_indented_marker_is_not_a_group(self):
        # A four-space-indented marker is CommonMark indented code, not a directive.
        readme = "## A\nx\n\n    <!-- nav-group: G -->\n\n## B\ny\n"
        self.assertEqual(self._groups(readme), [("index.md", None), ("a.md", None), ("b.md", None)])


class ComposeNavTests(unittest.TestCase):
    def test_doc_group_inserted_after_named_page_and_contiguous(self):
        readme_nav = [
            ("index.md", "Home", None),
            ("command-reference.md", "Command Reference", None),
            ("license.md", "License", None),
        ]
        doc_entries = [
            ("aws.md", "AWS Commands", "Command Details", "command-reference.md"),
            ("gcloud.md", "GCloud", "Command Details", "command-reference.md"),
            ("azure.md", "Azure Commands", "Command Details", "command-reference.md"),
            ("staging-state-transitions.md", "Stage Lifecycle", "Command Details", "command-reference.md"),
        ]
        errors: list[str] = []
        nav = b.compose_nav(readme_nav, doc_entries, errors.append)
        # Grouped docs are inserted after the anchor, contiguous, in input order.
        self.assertEqual(
            [n for n, _t, _g in nav],
            ["index.md", "command-reference.md", "aws.md", "gcloud.md", "azure.md", "staging-state-transitions.md", "license.md"],
        )
        self.assertEqual([g for _n, _t, g in nav if g], ["Command Details"] * 4)
        self.assertEqual(errors, [])

    def test_the_groups_and_the_order_are_those_of_the_readme(self):
        readme = (
            "## Documentation\n\n### Data\n\n| Page | What it is about |\n| --- | --- |\n"
            "| [Models](docs/models.md) | x |\n"
            "| [Search](docs/search.md) | x |\n\n### Time\n\n"
            "| [Dates](docs/dates.md) | x |\n\n## Next\n\n### Other\n\n| [No](docs/no.md) | x |\n"
        )
        self.assertEqual(
            b.doc_nav(readme),
            {
                "models.md": {"group": "Data", "after": "documentation.md"},
                "search.md": {"group": "Data", "after": "documentation.md"},
                "dates.md": {"group": "Time", "after": "search.md"},
            },
        )

    def test_the_groups_follow_documentation(self):
        readme_nav = [
            ("index.md", "Home", None),
            ("documentation.md", "Documentation", None),
            ("examples.md", "Examples", None),
        ]
        doc_entries = [(n, n, b.DOC_NAV[n]["group"], b.DOC_NAV[n]["after"]) for n in b.DOC_NAV]
        errors: list[str] = []
        nav = b.compose_nav(readme_nav, doc_entries, errors.append)
        names = [n for n, _t, _g in nav]
        self.assertEqual(names, ["index.md", "documentation.md", *b.DOC_NAV, "examples.md"])
        self.assertEqual({g for n, _t, g in nav if n in b.DOC_NAV}, {v["group"] for v in b.DOC_NAV.values()})
        self.assertEqual(errors, [])

    def test_missing_after_target_is_an_error(self):
        errors: list[str] = []
        b.compose_nav([("index.md", "Home", None)], [("aws.md", "AWS", "G", "nope.md")], errors.append)
        self.assertTrue(any("not in the nav" in e for e in errors))

    def test_ungrouped_doc_appended_at_tail(self):
        errors: list[str] = []
        nav = b.compose_nav([("index.md", "Home", None)], [("x.md", "X", None, None)], errors.append)
        self.assertEqual([n for n, _t, _g in nav], ["index.md", "x.md"])
        self.assertEqual(errors, [])


class HeroTests(unittest.TestCase):
    def test_hero_h1_regex_demotes_to_styled_paragraph(self):
        out = b.HERO_H1_RE.sub(r'<p class="hero-title"\1>\2</p>', "  <h1>gophper</h1>\n")
        self.assertEqual(out, '  <p class="hero-title">gophper</p>\n')  # no heading -> no toc id


class RewriteTests(unittest.TestCase):
    def test_readme_anchor_and_docs_prefix_rewrites(self):
        amap = {"the-core-namespace": "namespaces.md"}
        errors: list[str] = []
        out = b.rewrite_links(
            "See [core](#the-core-namespace) and [x](docs/x.md#some-heading).\n",
            amap,
            from_readme=True,
            err=errors.append,
        )
        self.assertIn("(namespaces.md#the-core-namespace)", out)
        self.assertIn("(x.md#some-heading)", out)
        self.assertEqual(errors, [])

    def test_asset_refs_move_to_their_site_path(self):
        # The repo keeps assets in .github/assets, which the site can't serve, so
        # every reference moves to the site path; page links still flatten.
        errors: list[str] = []
        out = b.rewrite_links(
            '<img src=".github/assets/icon.png"> ![s](.github/assets/social-preview.png) [p](docs/x.md)\n',
            {},
            from_readme=True,
            err=errors.append,
        )
        self.assertIn('src="assets/icon.png"', out)
        self.assertIn("(assets/social-preview.png)", out)
        self.assertIn("(x.md)", out)
        self.assertNotIn(".github/assets", out)
        self.assertEqual(errors, [])

    def test_asset_ref_on_a_subpage_gets_dotdot_after_moving(self):
        errors: list[str] = []
        out = b.rewrite_links('<img src=".github/assets/icon.png">\n', {}, from_readme=True, err=errors.append, sub_page=True)
        self.assertIn('src="../assets/icon.png"', out)

    def test_path_sharing_an_asset_prefix_is_not_moved(self):
        out = b.relocate_assets('<img src=".github/assets/icon.png.bak">\n')
        self.assertIn('src=".github/assets/icon.png.bak"', out)

    def test_repo_file_link_goes_to_github(self):
        errors: list[str] = []
        out = b.rewrite_links("[m](cmd/gophper/main.go#L1)\n", {}, from_readme=True, err=errors.append)
        self.assertIn("](https://github.com/mpyw/gophper/blob/main/cmd/gophper/main.go#L1)", out)
        self.assertEqual(errors, [])

    def test_missing_repo_file_link_is_an_error(self):
        errors: list[str] = []
        b.rewrite_links("[s](no/such/file.go)\n", {}, from_readme=True, err=errors.append)
        self.assertTrue(any("does not exist: no/such/file.go" in e for e in errors))

    def test_links_inside_inline_code_are_untouched(self):
        errors: list[str] = []
        out = b.rewrite_links("real [a](#x) but `[a](#x)` code\n", {"x": "page.md"}, from_readme=True, err=errors.append)
        self.assertIn("[a](page.md#x)", out)
        self.assertIn("`[a](#x)`", out)
        self.assertEqual(errors, [])

    def test_unmapped_anchor_is_an_error(self):
        errors: list[str] = []
        b.rewrite_links("[bad](#does-not-exist)\n", {}, from_readme=True, err=errors.append)
        self.assertTrue(any("does-not-exist" in e for e in errors))

    def test_ambiguous_duplicate_anchor_is_an_error(self):
        errors: list[str] = []
        b.rewrite_links("[d](#dup)\n", {"dup": "a.md"}, from_readme=True, err=errors.append, duplicates=frozenset({"dup"}))
        self.assertTrue(any("ambiguous anchor #dup" in e for e in errors))

    def test_doc_readme_backlinks_rewritten(self):
        amap = {"staging-workflow": "getting-started.md", "": "index.md"}
        errors: list[str] = []
        out = b.rewrite_links(
            "[w](../README.md#staging-workflow) [home](../README.md)\n", amap, from_readme=False, err=errors.append
        )
        self.assertIn("(getting-started.md#staging-workflow)", out)
        self.assertIn("(index.md)", out)
        self.assertEqual(errors, [])

    def test_img_size_moved_to_style(self):
        errors: list[str] = []
        out = b.rewrite_links('<img src="x.png" height="16" alt="">\n', {}, from_readme=True, err=errors.append)
        self.assertIn('style="height:16px"', out)

    def test_img_with_gt_in_quoted_attr_not_corrupted(self):
        errors: list[str] = []
        out = b.rewrite_links('<img alt="a > b" width="10" src="x.png">\n', {}, from_readme=True, err=errors.append)
        self.assertIn('alt="a > b"', out)  # attribute preserved intact
        self.assertIn("width:10px", out)

    def test_scheme_picture_split_into_toggled_imgs(self):
        errors: list[str] = []
        src = (
            '<picture>\n'
            '  <source media="(prefers-color-scheme: dark)" srcset="d.svg">\n'
            '  <img src="l.svg" alt="" width="8" height="8">\n'
            '</picture>\n'
        )
        out = b.rewrite_links(src, {}, from_readme=True, err=errors.append)
        self.assertNotIn("<picture", out)
        self.assertIn('src="l.svg#only-light"', out)
        self.assertIn('src="d.svg#only-dark"', out)
        self.assertEqual(out.count("width:8px;height:8px"), 2)  # both keep their size
        self.assertEqual(errors, [])

    def test_picture_inside_fence_is_kept(self):
        errors: list[str] = []
        src = '```html\n<picture><source media="(prefers-color-scheme: dark)" srcset="d.svg"><img src="l.svg"></picture>\n```\n'
        out = b.rewrite_links(src, {}, from_readme=True, err=errors.append)
        self.assertEqual(out, src)

    def test_picture_without_dark_source_is_kept(self):
        errors: list[str] = []
        src = '<picture><source media="(min-width: 600px)" srcset="w.png"><img src="n.png"></picture>\n'
        out = b.rewrite_links(src, {}, from_readme=True, err=errors.append)
        self.assertIn("<picture>", out)
        self.assertNotIn("#only-", out)

    def test_data_width_not_mistaken_for_width(self):
        errors: list[str] = []
        out = b.rewrite_links('<img data-width="9" src="x.png">\n', {}, from_readme=True, err=errors.append)
        self.assertNotIn("style=", out)  # no bogus dimension applied

    def test_div_gets_markdown_attr_once(self):
        errors: list[str] = []
        out = b.rewrite_links('<div align="center">\n', {}, from_readme=True, err=errors.append)
        self.assertIn('<div markdown="1" align="center">', out)
        # A div that already declares markdown is left alone.
        out2 = b.rewrite_links('<div markdown="span">\n', {}, from_readme=True, err=errors.append)
        self.assertEqual(out2.count("markdown="), 1)

    def test_details_gets_markdown_attr_once(self):
        # Without markdown="1", md_in_html leaves inline `code`/**bold**/tables
        # inside a <details> as literal text on the site (GitHub renders them).
        errors: list[str] = []
        out = b.rewrite_links("<details>\n", {}, from_readme=True, err=errors.append)
        self.assertIn('<details markdown="1">', out)
        # An existing markdown attribute is preserved, not doubled.
        out2 = b.rewrite_links('<details markdown="1" open>\n', {}, from_readme=True, err=errors.append)
        self.assertEqual(out2.count("markdown="), 1)

    def test_subpage_local_asset_src_gets_dotdot_prefix(self):
        errors: list[str] = []
        out = b.rewrite_links(
            '<img src="demo/x.gif"> <a href="https://z"> <img src="/root.png"> [md](docs/y.md)\n',
            {"": "index.md"},
            from_readme=True,
            err=errors.append,
            sub_page=True,
        )
        self.assertIn('src="../demo/x.gif"', out)  # relative local ref fixed
        self.assertIn('href="https://z"', out)  # absolute left alone
        self.assertIn('src="/root.png"', out)  # root-absolute left alone
        self.assertIn("[md](y.md)", out)  # Markdown link untouched (MkDocs handles it)
        self.assertEqual(errors, [])

    def test_home_page_local_asset_src_unprefixed(self):
        errors: list[str] = []
        out = b.rewrite_links('<img src="demo/x.gif">\n', {}, from_readme=True, err=errors.append, sub_page=False)
        self.assertIn('src="demo/x.gif"', out)
        self.assertNotIn("../demo", out)

    def test_summary_gets_an_id(self):
        errors: list[str] = []
        out = b.rewrite_links("<summary>Building From Source</summary>\n", {}, from_readme=True, err=errors.append)
        self.assertIn('id="building-from-source"', out)

    def test_unclosed_fence_in_a_doc_page_is_an_error(self):
        # docs/*.md are not split, so their fences are checked in rewrite_links.
        errors: list[str] = []
        b.rewrite_links("intro\n```sh\nnever closed\n", {}, from_readme=False, err=errors.append, label="docs/x.md")
        self.assertTrue(any("unclosed code fence in docs/x.md" in e for e in errors))


class GuardTests(unittest.TestCase):
    def test_reference_link_split_from_definition_is_an_error(self):
        readme = "## One\nSee [important][ref].\n## Two\n[ref]: #target\n### Target\ntext\n"
        errors: list[str] = []
        b.build_readme_pages(readme, errors.append)
        self.assertTrue(any("reference-style link" in e for e in errors))

    def test_reference_link_with_no_definition_is_ignored(self):
        # e.g. `#VERSION][~SHIFT]` version-syntax notation, not a real ref link.
        errors: list[str] = []
        b.build_readme_pages("## One\nUse [#VERSION][~SHIFT] syntax.\n", errors.append)
        self.assertEqual(errors, [])


class SiteSkipTests(unittest.TestCase):
    def test_site_skip_block_is_dropped(self):
        # Applied to both the README and each docs page: a GitHub-only nav row is
        # removed for the site (which has its own left-nav).
        s = "keep\n\n<!-- site:skip -->\n[<- Back to README](../README.md)\n<!-- /site:skip -->\n\nmore\n"
        out = b.SITE_SKIP_RE.sub("", s)
        self.assertNotIn("Back to README", out)
        self.assertIn("keep", out)
        self.assertIn("more", out)


class ResolveTests(unittest.TestCase):
    def test_directory_url_maps_to_index(self):
        self.assertEqual(resolve("command-reference/index.html", "../aws/", {"aws/index.html"}), "aws/index.html")

    def test_dotdot_resolves_to_home(self):
        self.assertEqual(resolve("aws/index.html", "..", {"index.html"}), "index.html")
        self.assertEqual(resolve("index.html", ".", {"index.html"}), "index.html")

    def test_extensionless_file_not_mistaken_for_dir(self):
        self.assertEqual(resolve("index.html", "LICENSE", {"LICENSE"}), "LICENSE")

    def test_query_string_is_stripped(self):
        self.assertEqual(resolve("index.html", "aws/?v=1", {"aws/index.html"}), "aws/index.html")

    def test_escape_above_root_is_rejected(self):
        self.assertIsNone(resolve("index.html", "../../etc/passwd", set()))

    def test_same_site_absolute_and_qualified(self):
        existing = {"aws/index.html"}
        self.assertEqual(resolve("index.html", "/gophper/aws/", existing), "aws/index.html")
        self.assertEqual(resolve("index.html", "https://mpyw.github.io/gophper/aws/", existing), "aws/index.html")

    def test_external_is_skipped(self):
        self.assertEqual(resolve("index.html", "https://example.com/x", set()), "EXTERNAL")
        self.assertEqual(resolve("index.html", "mailto:x@y.z", set()), "EXTERNAL")


class ReadmeTableTests(unittest.TestCase):
    README = "## Documentation\n\n### A\n\n| [X](docs/x.md) | x |\n| [Y](docs/y.md) | y |\n"

    def test_the_readme_links_each_page(self):
        self.assertEqual(d.readme_errors(self.README, {"x.md", "y.md"}), [])
        self.assertEqual(d.readme_errors(self.README, {"x.md", "y.md", "z.md"}), ["README.md: Documentation has no row for docs/z.md"])
        self.assertEqual(len(d.readme_errors(self.README, {"x.md"})), 1)


class DocsLinkTests(unittest.TestCase):
    PAGES = {"models.md", "routes.md"}

    def errors(self, text: str) -> list[str]:
        return d.page_errors("models.md", text, self.PAGES)

    def test_site_pages_readme_sections_and_urls_pass(self):
        text = (
            "[a](routes.md) [b](./routes.md#x) [c](../README.md#overview) [d](../README.md)\n"
            "[e](#here) [f](https://github.com/mpyw/gophper/blob/main/go.mod) [g](mailto:x@y.z)\n"
        )
        self.assertEqual(self.errors(text), [])

    def test_a_repository_file_needs_a_github_url(self):
        errors = self.errors("See [the fixture](../testdata/bench.php#L3).\n")
        self.assertEqual(len(errors), 1)
        self.assertIn("models.md:1", errors[0])
        self.assertIn("https://github.com/mpyw/gophper/blob/main/testdata/bench.php", errors[0])

    def test_html_reference_and_image_links_are_checked(self):
        for text in (
            '<img src="logo.png">\n',
            "<img src='logo.png'>\n",
            "<img src=logo.png>\n",
            "<a href = ../go.mod>x</a>\n",
            "[ref]: ../go.mod\n",
            "[ref]:\n  ../go.mod\n",
            "[`ref`]: <../go.mod>\n",
            "![x](../.github/assets/icon.png)\n",
        ):
            self.assertEqual(len(self.errors(text)), 1, text)

    def test_an_html_link_to_a_page_fails(self):
        self.assertIn("models.md:1: routes.md#x: the site build", self.errors('<td><a href="routes.md#x">x</a></td>\n')[0])
        self.assertEqual(self.errors('<a href="#here">x</a> <a href="https://example.com/a.md">y</a>\n'), [])

    def test_an_error_names_the_line_of_its_target(self):
        self.assertIn("models.md:5: ../go.mod", self.errors("```\nx\n```\n[ref]:\n../go.mod\n")[0])

    def test_a_readme_link_has_the_spelling_the_builder_rewrites(self):
        self.assertIn("write it as ../README.md", self.errors("[x](./../README.md#overview)\n")[0])

    def test_a_missing_page_and_a_bare_readme_fail(self):
        self.assertIn("there is no docs/nope.md", self.errors("[x](nope.md)\n")[0])
        self.assertIn("there is no docs/README.md", self.errors("[x](README.md#a)\n")[0])

    def test_links_in_code_are_ignored(self):
        self.assertEqual(self.errors("`[x](../go.mod)`\n```\n[y](../go.mod)\n```\n"), [])

    def test_the_repository_docs_pass(self):
        # The README of v0.2 holds everything, so there is no page yet.
        _, errors = d.docs_errors(d.DOCS)
        self.assertEqual(errors, [])

    def test_a_page_in_a_subfolder_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            docs = Path(tmp)
            (docs / "sub").mkdir()
            (docs / "models.md").write_text("[x](x.md)\n", encoding="utf-8")
            (docs / "sub" / "x.md").write_text("[y](../go.mod)\n", encoding="utf-8")
            count, errors = d.docs_errors(docs)
        self.assertEqual(count, 2)
        self.assertEqual([e.split(": ")[0] for e in errors], ["docs/models.md:1", "docs/sub/x.md", "docs/sub/x.md:1"])


class ConflictMarkers(unittest.TestCase):
    def test_a_marker_is_an_error_and_a_heading_is_not(self):
        text = "Title\n=======\n" + "<" * 7 + " HEAD\na\n" + ">" * 7 + " main\n"
        self.assertEqual(
            d.marker_errors("x.md", text),
            ["x.md:3: a merge conflict isn't resolved", "x.md:5: a merge conflict isn't resolved"],
        )


if __name__ == "__main__":
    unittest.main()
