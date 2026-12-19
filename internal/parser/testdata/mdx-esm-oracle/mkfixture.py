# mkfixture.py out [--append] dir:limit[:mode]... : pages MDX read, with the
# imports MDX read. mode "ok" (the default) takes pages MDX compiled; "crlf"
# takes compiled pages with CRLF line endings; "headings" takes compiled pages
# with the lines of the headings MDX read; "esm-error" takes pages whose
# ESM MDX rejects, or that export two defaults ("compiles": false), on which
# nothing may be bound. With
# --append the pages are added to out's.
import json, os, sys
args = sys.argv[2:]
out = []
if args and args[0] == "--append":
    out = json.load(open(sys.argv[1], encoding="utf-8"))
    args = args[1:]
for arg in args:
    d, limit, mode = (arg.split(":") + ["ok"])[:3]
    m = json.load(open(os.path.join(d, "mdx.json")))
    n = 0
    for f in sorted(m):
        if n >= int(limit):
            break
        page = open(os.path.join(d, f), encoding="utf-8", newline="").read()
        err = m[f].get("err")
        if mode == "esm-error":
            if not err or "import/exports" not in err and "duplicate layout" not in err:
                continue
        elif err or (mode == "crlf") != ("\r\n" in page):
            continue
        n += 1
        entry = {"name": os.path.basename(d) + "/" + f[:-4], "page": page,
                 "imports": [] if err else [{"line": x["line"], "end_line": x["endLine"], "specifier": x["spec"], "bindings": x["bindings"]} for x in m[f]["decls"]]}
        if err:
            entry["compiles"] = False
        elif mode == "headings":
            entry["headings"] = m[f]["headings"]
        out.append(entry)
json.dump(out, open(sys.argv[1], "w", encoding="utf-8"), ensure_ascii=False, indent=0)
print(len(out), "pages")
