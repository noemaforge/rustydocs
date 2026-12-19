// oracle.mjs dir: reads every .mdx page in dir with @mdx-js/mdx 3.1.1 and writes
// dir/mdx.json, the import declarations MDX read and the lines of the ATX
// headings at column one it read (the headings rustydocs' sections start at),
// or the error that stopped MDX parsing or compiling the page. Frontmatter (a closed ---/+++
// block opening on line 1, rustydocs' rule) is blanked first, as remark-frontmatter
// would consume it. Run with @mdx-js/mdx 3.1.1 and unist-util-visit installed.
import {compile, createProcessor} from '@mdx-js/mdx'
import {readFileSync, readdirSync, writeFileSync} from 'node:fs'
import {visit} from 'unist-util-visit'
const dir = process.argv[2]
const out = {}
const p = createProcessor()
function blankFrontmatter(text) {
  const lines = text.split('\n')
  const first = lines[0].replace(/^\ufeff/, '').replace(/[ \t]+$/, '')
  if (first !== '---' && first !== '+++') return text
  for (let i = 1; i < lines.length; i++) {
    if (lines[i].replace(/[ \t]+$/, '') === first) {
      for (let j = 0; j <= i; j++) lines[j] = ''
      return lines.join('\n')
    }
  }
  return text
}
for (const f of readdirSync(dir).filter(f => f.endsWith('.mdx')).sort()) {
  const text = blankFrontmatter(readFileSync(dir + '/' + f, 'utf8').replace(/\r\n/g, '\n'))
  let tree
  try { tree = p.parse(text) } catch (e) { out[f] = {err: String(e.message).split('\n')[0]}; continue }
  const decls = [], headings = []
  const lines = text.split('\n')
  visit(tree, 'heading', node => {
    const line = node.position.start.line
    if (/^#{1,6}\s+\S/.test(lines[line - 1].replace(/^\ufeff/, ''))) headings.push(line)
  })
  visit(tree, 'mdxjsEsm', node => {
    for (const s of node.data.estree.body) {
      if (s.type !== 'ImportDeclaration') continue
      decls.push({line: s.loc.start.line, endLine: s.loc.end.line, spec: s.source.value, bindings: s.specifiers.map(x => x.local.name)})
    }
  })
  // A page that parses may still not compile: two default exports, say.
  try { await compile(text) } catch (e) { out[f] = {err: 'compile: ' + String(e.message).split('\n')[0]}; continue }
  out[f] = {decls, headings}
}
writeFileSync(dir + '/mdx.json', JSON.stringify(out))
