import {
  createHighlighterCoreSync,
  getTokenStyleObject,
  type HighlighterCore,
} from "@shikijs/core"
import { createJavaScriptRegexEngine } from "@shikijs/engine-javascript"
import yaml from "@shikijs/langs/yaml"
import catppuccinLatte from "@shikijs/themes/catppuccin-latte"
import catppuccinMocha from "@shikijs/themes/catppuccin-mocha"

export interface HighlightedYamlSpan {
  content: string
  style: Record<string, string>
}

let yamlHighlighter: HighlighterCore | null = null

function getYamlHighlighter(): HighlighterCore {
  if (!yamlHighlighter) {
    yamlHighlighter = createHighlighterCoreSync({
      themes: [catppuccinLatte, catppuccinMocha],
      langs: [yaml],
      engine: createJavaScriptRegexEngine(),
    })
  }
  return yamlHighlighter
}

export function tokenizeYamlLines(code: string): HighlightedYamlSpan[][] {
  if (!code) return []
  const normalized = code.replace(/\r\n/g, "\n").replace(/\n$/, "")
  const { tokens } = getYamlHighlighter().codeToTokens(normalized, {
    lang: "yaml",
    themes: {
      light: "catppuccin-latte",
      dark: "catppuccin-mocha",
    },
    defaultColor: false,
  })
  return tokens.map((line) =>
    line.map((token) => ({
      content: token.content,
      style: token.htmlStyle ?? getTokenStyleObject(token),
    }))
  )
}
