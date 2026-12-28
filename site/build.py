#!/usr/bin/env python3
"""Builds the static project site (GitHub Pages) into site/_out.

Each file in site/pages/ starts with one line "title: <page title>", the rest is the page body (HTML).
Pages get the same head, navigation and footer. No JavaScript, no external requests, no cookies.
    python site/build.py
"""
import os
import shutil

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "_out")
NAV = [
    ("index.html", "Home"),
    ("install.html", "Install"),
    ("start.html", "Getting started"),
    ("queue.html", "Print queue"),
    ("production.html", "Series production"),
    ("projects.html", "Projects"),
    ("statistics.html", "Statistics"),
    ("maintenance.html", "Parts and service"),
    ("themes.html", "Themes"),
    ("features.html", "Features"),
    ("privacy.html", "Network use and privacy"),
    ("faq.html", "FAQ"),
    ("about.html", "About"),
]
REPO = "https://github.com/kuzubov/farmchestra"

HEAD = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'self'; img-src 'self'; style-src 'self'; script-src 'none'; form-action 'none'; base-uri 'none'">
<title>{title}</title>
<meta name="description" content="Farmchestra: free, open-source manager for 3D printer farms. Fully offline.">
<link rel="icon" href="favicon.ico">
<link rel="stylesheet" href="style.css">
</head>
<body>
<header>
  <a class="brand" href="index.html"><img src="icon-192.png" alt="" width="32" height="32"> Farmchestra</a>
  <nav>{nav}</nav>
</header>
<main>
"""

FOOT = """</main>
<footer>
  <p>Farmchestra is free software under the <a href="{repo}/blob/main/LICENSE">GNU AGPL v3.0</a>.
  <a href="{repo}">Source code</a> &middot; <a href="{repo}/releases">Releases</a> &middot;
  <a href="{repo}/issues">Issues</a> &middot; <a href="signing.html">Code signing</a> &middot;
  <a href="verify.html">Verify a download</a> &middot; <a href="privacy.html">Privacy</a></p>
  <p>This site has no cookies, no analytics and no third-party content. Not affiliated with Bambu Lab, Creality
  or any other printer maker; product names are trademarks of their owners.</p>
</footer>
</body>
</html>
"""


def main():
    if os.path.isdir(OUT):
        shutil.rmtree(OUT)
    os.makedirs(OUT)
    for name in ("style.css", "favicon.ico", "icon-192.png"):
        shutil.copy(os.path.join(HERE, name), OUT)
    shots = os.path.join(HERE, "img")
    if os.path.isdir(shots):
        shutil.copytree(shots, os.path.join(OUT, "img"))
    pages = sorted(f for f in os.listdir(os.path.join(HERE, "pages")) if f.endswith(".html"))
    for page in pages:
        with open(os.path.join(HERE, "pages", page), encoding="utf-8") as f:
            first, body = f.read().split("\n", 1)
        if not first.startswith("title: "):
            raise SystemExit(page + ": first line must be 'title: ...'")
        title = first[len("title: "):].strip()
        nav = " ".join(
            '<a href="%s"%s>%s</a>' % (href, ' class="on"' if href == page else "", label) for href, label in NAV
        )
        html = HEAD.format(title=title, nav=nav) + body.strip() + "\n" + FOOT.format(repo=REPO)
        html.encode("ascii")  # pages are ASCII only (entities for anything else)
        with open(os.path.join(OUT, page), "w", encoding="utf-8", newline="\n") as f:
            f.write(html)
    print("site built: %d pages in %s" % (len(pages), OUT))


if __name__ == "__main__":
    main()
