# gen-jsx.py outdir n seed : JSX text and attributes holding URLs, "//", "/*",
# apostrophes, quotes, backticks and "}"; expressions holding such JSX, on
# one line or several, with and without blank lines; JSX attribute
# expressions holding fragments; MDX comments over blank lines; then
# headings, imports and fenced code whose lines end with "}" (pages.json:
# jsx-text, seeds 1 to 3, n 3000).
import random, sys, os
out, n, seed = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
os.makedirs(out, exist_ok=True)
R = random.Random(seed)
cnt = [0]
def nm():
    cnt[0] += 1; return "C%d" % cnt[0]
TXT = ["https://example.com/a", "see https://x.io//y", "a // b", "a /* b", "it's", "don't stop", 'say "hi', "say 'hi'",
       "press `", "``", "a } b", "x}", "}", "{'}'}", "a */ b", "{`}`}", "http://a.b/c?d=e#f", "-- //", "' \" `"]
ATTR = ['href="https://example.com"', "title='it''s'", 'title="a // b"', "title='/* x'", 'data-x="`"',
        'title="}"', "title='a } b'", 'x={"//"}', "x={'}'}", "x={`}`}", "x={<>see https://x</>}",
        "x={<b>it's</b>}", "x={/* c */ 1}", 'x={a // c\n}', 'x={<>`</>}']
def tagname(): return R.choice(["a", "b", "kbd", "Card", "Note", "p", "span"])
def jsx(depth=0):
    t = tagname()
    attrs = " ".join(R.sample(ATTR, R.randint(0, 2)))
    inner = R.choice(TXT)
    if depth < 1 and R.random() < 0.3:
        inner = inner + " " + jsx(depth + 1)
    if R.random() < 0.15:
        inner = inner + " {" + R.choice(["1", "'}'", "`}`", "x // c\n", "/* } */ 2"]) + "}"
    sp = " " if attrs else ""
    return "<%s%s%s>%s</%s>" % (t, sp, attrs, inner, t)
def expr():
    j = jsx()
    body = R.choice([
        "true && %s" % j, "a ? %s : null" % j, "(%s)" % j, "[%s]" % j, "x.map(y => %s)" % j,
        "/* note */ %s" % j, "%s" % j, "cond &&\n  %s" % j, "cond && (\n  %s\n)" % j,
        "cond && (\n\n  %s\n)" % j, "\n%s\n" % j, "<>\n%s\n</>" % j,
    ])
    return "{" + body + "}"
def flow():
    return R.choice([
        lambda: expr(),
        lambda: jsx(),
        lambda: "<%s>\n%s\n</%s>" % ("Card", R.choice(TXT), "Card"),
        lambda: "<Card %s>%s</Card>" % (R.choice(ATTR), R.choice(TXT)),
        lambda: "<Card\n  %s\n/>" % R.choice(ATTR),
        lambda: "<Card\n\n  %s\n/>" % R.choice(ATTR),
        lambda: "{/* " + R.choice(TXT) + " */}",
        lambda: "{/*\n" + R.choice(TXT) + "\n\n" + R.choice(TXT) + "\n*/}",
        lambda: "{\n\n" + R.choice(["1", "'a'", "x"]) + "}",
        lambda: expr() + " " + jsx(),
        lambda: "Text with " + jsx() + " inline.",
        lambda: "Text with " + expr() + " inline.",
    ])()
def code():
    return R.choice([
        "```js\nfunction f() {\n  return result;\n}\n```",
        "````js\n  return result;\n}\n````",
        "~~~\nif (a) {\n  b()\n}\n~~~",
        "```jsx\n<a href=\"https://x\">y</a>\n{x}\n```",
        "```\n}\n```",
    ])
def block():
    return R.choice([
        lambda: "import %s from './%s.mdx'" % (nm(), R.choice("abc")),
        lambda: "## " + R.choice(["Install", "Configure", "Usage", "Notes"]),
        lambda: "# Title",
        lambda: "<%s />" % ("C%d" % R.randint(1, max(1, cnt[0]))),
        lambda: flow(), lambda: flow(), lambda: flow(),
        lambda: code(),
        lambda: "Some prose with `code` and a } brace.",
        lambda: "- item " + R.choice(TXT),
    ])()
for k in range(n):
    parts = ["import %s from './a.mdx'" % nm()]
    for _ in range(R.randint(3, 9)):
        parts.append(block())
    sep = [R.choice(["\n\n", "\n\n", "\n"]) for _ in parts]
    page = "".join(p + s for p, s in zip(parts, sep))
    open(os.path.join(out, "f%05d.mdx" % k), "w").write(page)
