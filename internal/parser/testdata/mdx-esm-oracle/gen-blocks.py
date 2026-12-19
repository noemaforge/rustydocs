# gen-blocks.py dir n seed: random MDX pages for the ESM block agreement check
# (pages.json: seed 7, n 1500): ESM blocks followed, with no blank line, by
# Markdown, JSX or code; ";"-separated statement sequences; duplicate and
# undeclared bindings; exports of every form; JSX and expressions spanning
# lines that hold headings and fences; CRLF and byte order marks.
import random, sys, os
out, n, seed = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
os.makedirs(out, exist_ok=True)
R = random.Random(seed)
cnt = [0]
def nm():
    cnt[0] += 1; return "C%d" % cnt[0]
def spec(): return R.choice(["./%s.mdx", "/snippets/%s.mdx", "./%s.jsx", "@pkg/%s"]) % R.choice("abc")
def imp(name=None):
    a = name or nm()
    return R.choice([
        "import %s from '%s'" % (a, spec()),
        "import { %s } from \"%s\"" % (a, spec()),
        "import * as %s from '%s'" % (a, spec()),
        "import {\n  %s,\n} from '%s'" % (a, spec()),
    ]) + R.choice(["", ";", " // c", "; /* c */"])
def exp():
    return R.choice([
        "export const meta = { title: 'x' }",
        "export const meta = {\n  title: 'x',\n}",
        "export const n = 1",
        "export const s = 'a'",
        "export const t = `\n# Not a heading\n~~~\n`",
        "export const code = `\n```js\nconsole.log(1)\n```\n`",
        "export function f(a) {\n  return a\n}",
        "export default function Layout({ children }) { return <main>{children}</main> }",
        "export { a as b } from './mod.js'",
        "export * from './mod.js'",
        "export const X = () => <div>x</div>",
        "export const Y = () => (\n  <div>\n    y\n  </div>\n)",
        "export class K extends Object {}",
        "export const g = a\n  / 2",
        "export let v = 1; export let w = 2",
        "export var q = 1",
        "export const r = /x/g",
        "export default {\n  a: 1,\n}",
    ])
def seq():
    # ";"-separated statements on one line
    parts = [R.choice([lambda: "export const z%d = 1" % cnt[0], lambda: "import %s from '%s'" % (nm(), spec()), lambda: "export let y%d = 2" % cnt[0]])() for _ in range(R.randint(2, 3))]
    return "; ".join(parts) + R.choice(["", ";"])
def md_after():
    return R.choice([
        "~~~mdx\nimport Ex from '/snippets/a.mdx'\n~~~",
        "```js\nx\n```",
        "<Card>\nimport In from '/snippets/a.mdx'\n</Card>",
        "<Note>text</Note>",
        "<Note />",
        "<Foo />",
        "</Card>",
        "<!-- c -->",
        "{/* comment */}",
        "{/*\n## In comment\n*/}",
        "# Heading",
        "## Heading",
        "- item",
        "- two words",
        "* item",
        "1. item",
        "> quote",
        "> two words",
        "> # qh",
        "| a | b |\n|---|---|",
        "***",
        "---",
        "___",
        "Some prose here.",
        "word",
        "===",
        "(paren)",
        "[link](/x)",
        ";",
        "  .x",
        "+ y",
        "<A b={1}\n  c=\"d\" />",
    ])
def flow_span():
    return R.choice([
        "{/*\n## Commented heading\n```js\n*/}",
        "<Card\n  title=\"# not a heading\"\n/>",
        "<A b={`\n## inner\n~~~\n`} />",
        "{`\n# x\n`}",
        "<Tabs items={[\n  'a',\n  'b',\n]}>",
    ])
def block():
    k = R.random()
    if k < 0.18: return "\n".join(imp() for _ in range(R.randint(1, 3)))
    if k < 0.28: return exp()
    if k < 0.36: return seq()
    if k < 0.55:
        head = R.choice([imp, exp, seq])()
        return head + "\n" + md_after()
    if k < 0.62:
        a = nm()
        return imp(a) + R.choice(["\n", "\n\n"]) + R.choice([imp(a), "export const %s = 1" % a, "export var %s = 1" % a, "export function %s() {}" % a])
    if k < 0.72: return flow_span()
    if k < 0.80: return R.choice(["## Section", "# Title", "### Sub"]) + "\n\n" + R.choice(["text", "<A />", "<B />"])
    if k < 0.86: return R.choice(["```", "~~~"]) + "\n" + R.choice(["# fenced", "import F from './f.mdx'"]) + "\n" + R.choice(["```", "~~~"])
    return R.choice(["Some text.", "<Foo />", "- list\n- items", "> q"])
for i in range(n):
    parts = []
    if R.random() < 0.2:
        parts.append(R.choice(["---\ntitle: T\n---", "+++\ntitle = 'x'\n+++"]))
    for _ in range(R.randint(1, 7)):
        parts.append(block())
    text = ""
    for j, b in enumerate(parts):
        if j: text += R.choice(["\n\n", "\n\n", "\n", "\n  \n"])
        text += b
    text += "\n"
    if R.random() < 0.08: text = "\ufeff" + text
    if R.random() < 0.25: text = text.replace("\n", "\r\n")
    open(os.path.join(out, "d%05d.mdx" % i), "w", encoding="utf-8", newline="").write(text)
