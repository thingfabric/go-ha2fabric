#!/usr/bin/env python3
"""Classify home-assistant/core cites in go-ha2fabric between two tags.

usage: analyze.py REPO CORE OLDTAG NEWTAG OUT.json
"""
import json, os, re, subprocess, sys

repo, core, old, new, out = sys.argv[1:6]
S = os.path.dirname(out)
files_old = set(open(os.path.join(S, "files-old.txt")).read().split())
files_new = set(open(os.path.join(S, "files-new.txt")).read().split())

SKIP_DIRS = {".git", "notes", "held", "reports"}
SKIP_FILES = {"changelog.md", "addon/CHANGELOG.md", "script/cite/main_test.go", "cmd/ha2fabric/supervisor.go"}
EXT = (".go", ".md", ".json", ".yaml", ".yml", ".txt")
NOT_CORE = ("supervisor/", "ingress.py", "webrtc_models/", "rows/", "contract/")  # Supervisor cites, not core

FILE_RE = re.compile(r"([A-Za-z0-9_][A-Za-z0-9_./-]*\.(?:py|yaml|json)):(?:\n[ \t]*(?://|#)?[ \t]*)?(\d+)(?:-(\d+))?(?![.\d])")
CONT_RE = re.compile(r"(?:[,;]?[\s/#]*(?:and[\s/#]+)?:(\d+)(?:-(\d+))?(?![.\d])|,[ \t]*(?:\n[ \t]*(?://|#)?[ \t]*)?(?![0-9]{4}\.)(\d+)(?:-(\d+))?(?![.\d]))")

cache = {}
def show(tag, path):
    k = (tag, path)
    if k not in cache:
        r = subprocess.run(["git", "-C", core, "show", f"{tag}:{path}"], capture_output=True, text=True)
        cache[k] = r.stdout.split("\n") if r.returncode == 0 else None
    return cache[k]

def resolve(p):
    cands = [p, "homeassistant/" + p, "homeassistant/components/" + p, "homeassistant/helpers/" + p]
    hits = [c for c in cands if c in files_old]
    if len(hits) > 1:
        hits = hits[:1]  # the literal path wins
    if not hits:
        hits = sorted(f for f in files_old if f.endswith("/" + p) and f.startswith("homeassistant/"))
    return hits

def lineno(text, off):
    return text.count("\n", 0, off) + 1

results = []
for root, dirs, fs in os.walk(repo):
    dirs[:] = [d for d in dirs if d not in SKIP_DIRS]
    for f in fs:
        rel = os.path.relpath(os.path.join(root, f), repo)
        if rel in SKIP_FILES or not f.endswith(EXT):
            continue
        text = open(os.path.join(root, f), errors="replace").read()
        if "2026.10.3" not in text and not re.search(r"\.(py|yaml):\d", text):
            continue
        for m in FILE_RE.finditer(text):
            p = m.group(1)
            if any(n in p for n in NOT_CORE) or p.startswith("testdata/"):
                continue
            refs = [(m.group(2), m.group(3), m.start(), m.start(2), m.end(3) if m.group(3) else m.end(2))]
            pos = m.end()
            while True:
                c = CONT_RE.match(text, pos)
                if not c:
                    break
                g1, g2 = (1, 2) if c.group(1) else (3, 4)
                refs.append((c.group(g1), c.group(g2), c.start(), c.start(g1), c.end(g2) if c.group(g2) else c.end(g1)))
                pos = c.end()
            hits = resolve(p)
            for a, b, off, s0, s1 in refs:
                a = int(a); b = int(b) if b else a
                rec = {"span": [s0, s1], "file": rel, "line": lineno(text, off), "cite": p, "range": f"{a}-{b}" if b != a else str(a)}
                if len(hits) != 1:
                    rec["class"] = "unresolved" if not hits else "ambiguous"
                    rec["cands"] = hits[:5]
                    results.append(rec); continue
                path = hits[0]; rec["path"] = path
                o = show(old, path); n = show(new, path)
                if o is None:
                    rec["class"] = "unresolved"; results.append(rec); continue
                blk = o[a-1:b]
                if n is None:
                    rec["class"] = "gone"; results.append(rec); continue
                if n[a-1:b] == blk:
                    rec["class"] = "same"
                else:
                    L = len(blk); found = [i+1 for i in range(len(n)-L+1) if n[i:i+L] == blk]
                    if len(found) == 1:
                        rec["class"] = "moved"; s = found[0]
                        rec["new"] = f"{s}-{s+L-1}" if L > 1 else str(s)
                    else:
                        rec["class"] = "changed" if not found else "moved-ambiguous"
                        rec["found"] = found[:5]
                        import difflib
                        sm = difflib.SequenceMatcher(None, o, n, autojunk=False)
                        def mp(x):
                            for tag,i1,i2,j1,j2 in sm.get_opcodes():
                                if i1 <= x-1 < i2:
                                    return j1 + (x-1-i1) + 1 if tag == "equal" else j1 + 1
                            return None
                        na, nb = mp(a), mp(b)
                        rec["new"] = f"{na}-{nb}"
                        rec["diff"] = "\n".join(difflib.unified_diff(blk, n[(na or 1)-1:(nb or na or 1)], lineterm="", n=0))[:1500]
                results.append(rec)

json.dump(results, open(out, "w"), indent=1)
from collections import Counter
print(Counter(r["class"] for r in results))
