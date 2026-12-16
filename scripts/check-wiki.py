"""Check wiki navigation and tutorial examples without a running cluster."""
from pathlib import Path
import re
import subprocess
from urllib.parse import unquote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
WIKI = ROOT / "docs/wiki"


def check_links(page, text):
    for link in re.findall(r"\]\(([^)]+)\)", text):
        url = urlsplit(link)
        if url.scheme or url.netloc:
            continue
        target = (page.parent / unquote(url.path)).resolve() if url.path else page
        if ROOT not in target.parents or not target.exists():
            raise ValueError(f"{page.name}: missing target {link}")
        if url.fragment:
            headings = re.findall(r"^#+ (.+)$", target.read_text(), re.MULTILINE)
            anchors = {re.sub(r"[^\w -]", "", h.lower()).replace(" ", "-") for h in headings}
            if unquote(url.fragment) not in anchors:
                raise ValueError(f"{page.name}: missing heading {link}")


def check_examples(page, text):
    for language, block in re.findall(r"^```(bash|sh|yaml)\n(.*?)\n```", text, re.S | re.M):
        if language in ("bash", "sh"):
            subprocess.run([language, "-n"], input=block, text=True, check=True)
        elif page.name == "24-enable-features.md":
            rendered = subprocess.run(["helm", "template", "auto-agent", "charts/auto-agent",
                                       "-n", "auto-agent", "-f", "-"], cwd=ROOT, input=block,
                                      text=True, stdout=subprocess.PIPE, check=True).stdout
            expected = (['WATCH_NAMESPACES: "pilot"', 'FIX_NAMESPACES: "pilot"',
                         'AUTO_MODE: "dry-run"', 'RELOAD_SECRETS: "false"']
                        if "watchNamespaces:" in block else ["name: pilot-integrations", "key: llm-key"])
            for token in expected:
                if token not in rendered:
                    raise ValueError(f"{page.name}: missing rendered value {token}")


def main():
    index = (WIKI / "README.md").read_text()
    pages = sorted(WIKI.glob("*.md"))
    for page in pages:
        if page.name != "README.md" and f"]({page.name})" not in index:
            raise ValueError(f"Missing wiki index link for {page.name}")
        text = page.read_text()
        check_links(page, text)
        if page.name.startswith(("02-", "08-", "24-")):
            check_examples(page, text)
    print(f"Checked {len(pages)} wiki pages, tutorial shell syntax and Helm overlays")


if __name__ == "__main__":
    main()
