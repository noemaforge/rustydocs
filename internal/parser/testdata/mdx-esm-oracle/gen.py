# gen.py dir n seed: random MDX pages for the import recognizer agreement check (pages.json: seed 1000, n 1600).
import random, sys, os
d = sys.argv[1]; n = int(sys.argv[2]); seed = int(sys.argv[3])
os.makedirs(d, exist_ok=True)
r = random.Random(seed)
esm = [
 "import A from './a.mdx'", "import B from './b.mdx';", "import '/s.css'", "import '/s.css';",
 "import { C, D as E } from './c.mdx' // note `", "import F from './f.mdx'; import G from './g.mdx'",
 "import {\n  H,\n} from './h.mdx'", "import I from './i.mdx' /* a\nb */", "import J from './j.mdx' // {/*",
 "import K from './k.mdx'; export const x = 1", "export const y = 2", "import * as NS from './ns.mdx'",
 "import L, { M } from './lm.mdx'", "import N from './n.mdx' // `x`", "import O from './o.mdx' /* ` */",
 "import P from \"./p.mdx\"", "import Q from './q.mdx' /* {/* */", "import R from './r.mdx' // ``",
 "import S from './s.mdx' /* `` */", "import T from './t.mdx' // */}", "import U from './u.mdx'\t;\t// x",
 "import V from './v.mdx' /* x */ ; /* y */", "import X from './x.mdx' // \u00a0`",
 "import\tY from './y.mdx'", "import\nZ from './z.mdx'", " import A1 from './a1.mdx'", "  import A2 from './a2.mdx'",
 "\timport A3 from './a3.mdx'", "    import A4 from './a4.mdx'", "import A5 from './a5.mdx'\n  import A6 from './a6.mdx'",
 "import A7 from './a7.mdx'\nimport\tA8 from './a8.mdx'", "export const tpl = `\nimport T1 from './t1.mdx'\n`", "export const fence = `\n~~~js\nx\n~~~\n`", "export const open = `\n~~~\n`",
 "export const code = `\n<Note>\n\nimport T2 from './t2.mdx'\n`", "export const re = /`/", "export const Kbd = () => <kbd>`</kbd>\nimport T3 from './t3.mdx'",
 "export const L = () => <>\n  <b>{`${1}`}</b>\n</>", "export const n = 1 < 2 ? 3 : 4\nimport T4 from './t4.mdx'",
 "export const obj = {\n  a: 1,\n\n  b: 2,\n}\nimport A9 from './a9.mdx'", "export function F1() {\n\n  return 1\n}",
 "import B1 from './b1.mdx'\u2028import B2 from './b2.mdx'", "import B3 from './b3.json' with { type: 'json' }",
 "import B4 from './b4.mdx'\n/*\nimport B5 from './b5.mdx'\n*/", "import B6 from './b6.mdx'\n// import B7 from './b7.mdx'",
 "export const s = 'import B8 from \"./b8.mdx\"'",
 "export default function X() {}", "export * from './x.mdx'", "import C1 from './c1.mdx'\u2029<A />",
 "import C2 from './c2.mdx' /* ``` */", "export const c = `\n```js\nx\n```\n`", "import C3 from './c3.mdx'\n\n  import C4 from './c4.mdx'",
 "export const C5 = () => <p>Press the ` key</p>", "export const C6 = () => (\n  <div>\n\n    x\n  </div>\n)\nimport C7 from './c7.mdx'",
]
prose = [
 "# Head", "text `code` more", "a ` tick", "``double`` x", "\\` esc", "{/* c */}", "{/* multi\nline ` */}",
 "{/* x `` */}", "inline {/* c */} text", "```js\nimport Z1 from './z1.mdx'\n```", "~~~\ncode\n~~~", "<Card>\n\n</Card>",
 "<A />", "- item", "> quote `", "`import Y1 from './y1.mdx'`", "{/* open", "close */}", "`` a ` b ``", "```\nfence ` {/*\n```",
 "{/*\n\nimport C2 from './c2.mdx'\n\n*/}", "{/* TODO: the ` key */}", "{/*\n  ```js\n  old example\n*/}",
 "{/*\n```\n*/}", "Some text", "Some text\nmore text", "> # quoted heading", ">", "- # item heading", "-", "*", "1. one",
 "2. two", "***", "---", "Title\n===", "Title\n---", "===", "<Note>", "</Note>", "<Note>\ntext\n</Note>", "<A /> text",
 "<B b=\"x>y\" />", "<Card\n  title=\"x\"\n/>", "<Card title=\"a\nb\" />", "{1}", "{1} <A />", "<A />{1}", "{/* a */}{/* b */}",
 "[x]: /url", "    indented text", "    ```\n    fenced\n    ```", "| a | b |", "#hashtag", "####### seven",
 "text  ", "\t# tabbed heading", "{/* a */ }", "<A></A>", "<>\nfrag\n</>",
 "## The `x", "# Title `", "<A b=\"`\" />", "{\n  a\n}", "{'}'}", "<B c={'}'} />", "<B c={`${1}}`} />",
 "> - item", "> > nested", "- > quoted in list", "  - nested item", "1) paren item", "<B\n\n/>", "{\n\n1}",
 "> text\n===", "- item\n-", "- item\n*", "> q\n1.", "<A />\n`", "`\n<A />", "text {/*\n\n*/}",
 "Use `{/*` in code.", "<Card code=\"\n```\n\" />", "<Card x={`\n~~~\n`} />", "{/*\nUse `x\n*/}", ">\t# tab quote", "\\{/* escaped", "{/* a */}\n```js",
]
fms = ["---\ntitle: x\n---\n", "---\ndescription: |\n  Run this:\n  ```bash\n  make\n---\n",
       "---\nexample: |\n  import FM from './fm.mdx'\n---\n", "+++\ntitle = 'x'\n+++\n"]
for i in range(n):
    blocks = []
    for _ in range(r.randint(1, 8)):
        if r.random() < 0.5:
            blocks.append("\n".join(r.choice(esm) for _ in range(r.randint(1, 3))))
        else:
            blocks.append("\n".join(r.choice(prose) for _ in range(r.randint(1, 3))))
    out = ""
    for j, b in enumerate(blocks):
        if j:
            out += "\n\n" if r.random() < 0.6 else "\n"
        out += b
    if r.random() < 0.25:
        out = r.choice(fms) + ("\n" if r.random() < 0.5 else "") + out
    if r.random() < 0.05:
        out = "\ufeff" + out
    open(os.path.join(d, f"p{i:05d}.mdx"), "w", encoding="utf-8").write(out + "\n")
