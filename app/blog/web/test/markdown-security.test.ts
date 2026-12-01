import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { createMarkdownParser } from '@comark/vue/parse'
import { createBlogMarkdownPlugins, preprocessMermaidFences, type TocItem } from '../app/utils/markdown.ts'

function collectTags(nodes: unknown[]): string[] {
  const tags: string[] = []
  for (const node of nodes) {
    if (Array.isArray(node) && typeof node[0] === 'string') {
      tags.push(node[0])
      if (node.length > 2) {
        tags.push(...collectTags(node.slice(2)))
      }
    }
  }
  return tags
}

function collectHrefs(nodes: unknown[]): string[] {
  const hrefs: string[] = []
  for (const node of nodes) {
    if (Array.isArray(node) && typeof node[0] === 'string') {
      const props = (node[1] ?? {}) as Record<string, unknown>
      if (typeof props.href === 'string') {
        hrefs.push(props.href)
      }
      if (node.length > 2) {
        hrefs.push(...collectHrefs(node.slice(2)))
      }
    }
  }
  return hrefs
}

describe('Comark security whitelist and TOC extraction', () => {
  it('converts top-level mermaid code fences into encoded ::mermaid blocks', () => {
    const input = 'Intro\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nOutro'
    const output = preprocessMermaidFences(input)
    assert.match(output, /::mermaid\{code="flowchart%20LR%0A%20%20A%20--%3E%20B"\}/)
  })

  it('strips <script>, <iframe>, non-whitelisted components, and javascript: links while keeping whitelisted MDC and TOC', async () => {
    let capturedToc: TocItem[] = []
    const parse = createMarkdownParser({
      plugins: createBlogMarkdownPlugins((items) => {
        capturedToc = items
      }, false),
    })

    const source = [
      '## 核心设计',
      '',
      '::alert{type="info" title="提示"}',
      '安全组件内容',
      '::',
      '',
      '::studio-post-editor',
      '非白名单内部组件应被剥离',
      '::',
      '',
      '<script>window.__pwned = true</script>',
      '<iframe src="https://evil.example"></iframe>',
      '',
      '[恶意链接](javascript:alert(1)) 与 [正常链接](https://plateau.localhost/docs)',
    ].join('\n')

    const tree = await parse(source)
    const tags = collectTags(tree.nodes)
    assert.ok(tags.includes('alert'), 'whitelisted ::alert should remain')
    assert.ok(!tags.includes('script'), '<script> must be stripped')
    assert.ok(!tags.includes('iframe'), '<iframe> must be stripped')
    assert.ok(!tags.includes('studio-post-editor'), 'non-whitelisted component must be stripped')

    const hrefs = collectHrefs(tree.nodes)
    assert.ok(!hrefs.some(h => h.toLowerCase().startsWith('javascript:')), 'javascript: protocol must be stripped')
    assert.ok(hrefs.includes('https://plateau.localhost/docs'), 'https:// link should be preserved')

    assert.equal(capturedToc.length, 1)
    assert.equal(capturedToc[0]?.text, '核心设计')
  })
})
