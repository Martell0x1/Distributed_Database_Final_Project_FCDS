"""Render docs/REPORT.md to docs/REPORT.pdf.

Usage: python docs/tools/build_report.py   (needs: pip install markdown weasyprint)
"""
import pathlib

import markdown
from weasyprint import HTML

DOCS = pathlib.Path(__file__).resolve().parents[1]

CSS = """
@page { size: A4; margin: 18mm 16mm 18mm 16mm;
        @bottom-center { content: "RoachBank - page " counter(page) " of " counter(pages);
                         font-size: 8pt; color: #777; } }
body { font-family: "DejaVu Sans", Helvetica, Arial, sans-serif; font-size: 9.6pt; line-height: 1.42; color: #222; }
h1 { font-size: 20pt; color: #2b5797; margin: 0 0 6pt 0; }
h2 { font-size: 14pt; color: #2b5797; border-bottom: 1.5px solid #2b5797; padding-bottom: 2pt; margin-top: 18pt;
     page-break-after: avoid; }
h3 { font-size: 11.5pt; color: #1e7145; margin-top: 12pt; page-break-after: avoid; }
table { border-collapse: collapse; margin: 6pt 0 10pt 0; width: 100%; page-break-inside: avoid; font-size: 8.8pt; }
th, td { border: 1px solid #c8cdd6; padding: 3pt 6pt; text-align: left; vertical-align: top; }
th { background: #eef3fb; }
code { font-family: "DejaVu Sans Mono", monospace; font-size: 8.4pt; background: #f4f5f7; padding: 0 2pt; }
pre { background: #f4f5f7; border: 1px solid #dde1e7; padding: 6pt 8pt; font-size: 8pt; line-height: 1.3;
      white-space: pre-wrap; page-break-inside: avoid; }
pre code { background: none; padding: 0; }
img { max-width: 100%; display: block; margin: 6pt auto; }
hr { border: none; border-top: 1px solid #ccc; }
a { color: #2b5797; text-decoration: none; }
"""

md = (DOCS / "REPORT.md").read_text()
body = markdown.markdown(md, extensions=["tables", "fenced_code", "sane_lists"])
html = f"<html><head><meta charset='utf-8'><style>{CSS}</style></head><body>{body}</body></html>"
HTML(string=html, base_url=str(DOCS)).write_pdf(DOCS / "REPORT.pdf")
print("wrote", DOCS / "REPORT.pdf")
