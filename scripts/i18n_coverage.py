#!/usr/bin/env python3
"""Show how much of en-US each language file translates.

Usage: scripts/i18n_coverage.py [lang]   e.g. scripts/i18n_coverage.py de-DE
With a language, also print the keys it is missing with their English text, ready to translate.
Missing keys show in English in the app: the server merges each language over en-US.
"""
import json
import pathlib
import sys

root = pathlib.Path(__file__).resolve().parent.parent / "i18n"
en = json.loads((root / "en-US.json").read_text(encoding="utf-8"))

if len(sys.argv) > 1:
    lang = json.loads((root / f"{sys.argv[1]}.json").read_text(encoding="utf-8"))
    missing = {k: v for k, v in en.items() if k not in lang}
    print(json.dumps(missing, ensure_ascii=False, indent=2))
    sys.exit(0)

for path in sorted(root.glob("*.json")):
    lang = json.loads(path.read_text(encoding="utf-8"))
    done = sum(1 for k in en if k in lang)
    print(f"{path.stem:8} {done:5}/{len(en)}  {100 * done / len(en):5.1f}%")
