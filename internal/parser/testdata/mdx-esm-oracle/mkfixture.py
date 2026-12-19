# mkfixture.py out dir:limit... : pages MDX compiled, with the imports MDX read.
import json, os, sys
out = []
for arg in sys.argv[2:]:
    d, limit = arg.split(":")
    m = json.load(open(os.path.join(d, "mdx.json")))
    n = 0
    for f in sorted(m):
        if "err" in m[f] or n >= int(limit):
            continue
        n += 1
        page = open(os.path.join(d, f), encoding="utf-8").read()
        out.append({"name": os.path.basename(d) + "/" + f[:-4], "page": page,
                    "imports": [{"line": x["line"], "end_line": x["endLine"], "specifier": x["spec"], "bindings": x["bindings"]} for x in m[f]["decls"]]})
json.dump(out, open(sys.argv[1], "w"), ensure_ascii=False, indent=0)
print(len(out), "pages")
