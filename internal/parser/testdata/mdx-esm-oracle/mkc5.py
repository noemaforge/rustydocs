# mkc5.py out : pages of one export each, after an import and before a
# heading, in shapes a token lexer easily misreads (see
# TestImportDeclarations_AgreeWithMDX). Run oracle.mjs on out, then
# mkfixture.py; pages.json holds, for each statement, the page importing B on
# the line after it and, past the keyword-property loop, also the page with a
# blank line before B (the pages MDX compiles; the reviewer's repros are in
# review4).
import os, sys, itertools
out = sys.argv[1]; os.makedirs(out, exist_ok=True)
I = "import Note from '/snippets/note.mdx'"
KW = ["default","from","in","new","class","delete","async","let","return","typeof","of","as","import","export",
      "await","yield","void","instanceof","case","do","else","extends","throw","function","const","var","static","get","set"]
S = []
# keyword property access in many positions
for k in KW:
    S += [f"export const a = x.{k}", f"export const a = x?.{k}", f"export const a = x.{k} === true",
          f"export const a = x.{k} || []", f"export const a = x.{k} ? 1 : 2", f"export const a = x.{k} / 2",
          f"export const a = x.{k} < 3", f"export const a = f(x.{k})", f"export const a = x.{k}\nexport const b = 1",
          f"export const a = x.{k}.y", f"export const a = {{ {k}: 1 }}.{k}", f"export const a = [x.{k}]",
          f"export const a = x\n  .{k}"]
# contextual keywords as names
for k in ["from","as","of","async","get","set","static","target","meta"]:
    S += [f"export const {k} = 1", f"export let {k} = 1, b = {k}", f"export function {k}() {{}}",
          f"export const b = 1, {k} = 2", f"export const x = {k}\nexport const {k} = 1", f"export {{ {k} }} from './x.js'",
          f"export const x = 1\nexport {{ x as {k} }}"]
S += ["export const f = async x => x", "export const f = async (x) => await x", "export const f = async function () { await 1 }",
      "export async function f() {\n  const r = await fetch('/x')\n  return r.json()\n}", "export const g = function* () { yield 1 }",
      "export class A {\n  static x = 1\n  #p = 2\n  get v() { return this.#p }\n  async m() { await 1 }\n}",
      "export default class extends Base {}", "export const C = class extends Base { render() { return <div /> } }",
      "export const C = (await import('./c.js')).default", "export const m = import.meta.url",
      # regex after paren / brace / keyword
      "export function t(x) {\n  if (x) /'/.test(x)\n  return 1\n}", "export function t(x) {\n  if (x) /`/.test(x)\n  return 1\n}",
      "export function t(x) {\n  while (x) /\"/.exec(x)\n}", "export const r = (a + b) / 2", "export const r = (a) / 2 / (b)",
      "export const r = [1][0] / 2", "export function t(s) {\n  return /'/.test(s) ? 1 : 2\n}", "export const re = /[/]'/g",
      "export const ok = typeof x === 'string' && /a'b/.test(x)", "export const v = x++ / 2",
      "export function t() {\n  for (const c of s) /x/.test(c)\n}",
      "export function t() {\n  if (a) {}\n  /x'/.test(b)\n}",
      # export * as across lines
      "export * as ns\n  from './x.js'", "export *\n  from './x.js'", "export * as\n  ns from './x.js'", "export {\n  a\n} from './x.js'",
      "export { a }\n  from './x.js'", "export * as default from './x.js'",
      # line continuations
      "export const s = 'a\\\n b'", "export const s = \"a\\\n b\\\n c\"", "export const s = 'a\\\n'", "export const s = ['x\\\ny', 1]",
      # JSX in exports
      "export const A = () => <p>Don't stop</p>", "export const A = () => <p>it's {x} isn't</p>",
      "export const A = () => (\n  <div>\n    <p>Don't</p>\n    {a < b ? 'x' : \"y\"}\n  </div>\n)",
      "export const A = () => <>{`a`}<b>`</b></>", "export const A = ({ x }) => x && <span>{x}'s</span>",
      "export const A = () => <a href=\"/x\">a / b</a>", "export const A = () => <div style={{ width: 1 / 2 }} />",
      "export function A() {\n  const w = (a + b) / 2\n\n  return <div style={{ width: w }}>it's</div>\n}",
      "export const A = () => {\n  if (x) return <p>a</p>\n  return null\n}",
      # blank lines inside
      "export const o = {\n  a: 1,\n\n  b: x.default,\n}", "export const t = `\n# not a heading\n\n```js\nx\n```\n`",
      "export function F() {\n\n  return x.default\n}",
      "export const f = function ()\n{\n  return 1\n}", "export function f()\n{\n  return 1\n}",
      "export const a = 1; export const b = x.from;", "export const a = b\n;[1].forEach(f)",
     ]
TAILS = ["\n\n# H\n\n<Note />\n", "\n\n# H\n\nimport B from '/snippets/b.mdx'\n\n<Note /> <B />\n", "\nimport B from '/snippets/b.mdx'\n\n# H\n\n<Note />\n",
         "\n\n```js\ncode\n```\n\n## H2\n"]
n = 0
for s in S:
    for t in TAILS:
        open(os.path.join(out, "k%04d.mdx" % n), "w", newline="").write(I + "\n" + s + t); n += 1
print(n)
