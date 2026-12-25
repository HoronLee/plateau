export interface AnsiSegment {
  text: string
  colorVar?: string
  bold?: boolean
  dim?: boolean
}

const ESC = String.fromCharCode(0x1b)
const BEL = String.fromCharCode(0x07)
const ANSI_STRIP_PATTERN = new RegExp(
  `${ESC}(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^${BEL}${ESC}]*(?:${BEL}|${ESC}\\\\))`,
  "g"
)
const ANSI_SGR_PATTERN = new RegExp(`${ESC}\\[([0-9;]*)m`, "g")

const SGR_COLOR_MAP: Record<number, string> = {
  30: "var(--color-dark-text-muted)",
  31: "var(--color-dark-danger)",
  32: "var(--color-dark-success)",
  33: "var(--color-dark-warning)",
  34: "var(--color-dark-primary)",
  35: "var(--color-dark-primary)",
  36: "var(--color-dark-primary)",
  37: "var(--color-dark-text-primary)",
  90: "var(--color-dark-text-muted)",
  91: "var(--color-dark-danger)",
  92: "var(--color-dark-success)",
  93: "var(--color-dark-warning)",
  94: "var(--color-dark-primary)",
  95: "var(--color-dark-primary)",
  96: "var(--color-dark-primary)",
  97: "var(--color-dark-text-primary)",
}

export function stripAnsi(input: string): string {
  if (!input.includes("\u001b")) return input
  return input.replace(ANSI_STRIP_PATTERN, "")
}

export function parseAnsiSegments(line: string): AnsiSegment[] {
  if (!line.includes("\u001b")) {
    return [{ text: line }]
  }

  const segments: AnsiSegment[] = []
  let colorVar: string | undefined
  let bold = false
  let dim = false
  let lastIndex = 0

  ANSI_SGR_PATTERN.lastIndex = 0
  let match = ANSI_SGR_PATTERN.exec(line)
  while (match !== null) {
    if (match.index > lastIndex) {
      const chunk = stripAnsi(line.slice(lastIndex, match.index))
      if (chunk) {
        segments.push({ text: chunk, colorVar, bold, dim })
      }
    }

    const rawParams = match[1]
    const codes = rawParams === "" ? [0] : rawParams.split(";").map((part) => Number(part || "0"))
    for (const code of codes) {
      if (code === 0) {
        colorVar = undefined
        bold = false
        dim = false
      } else if (code === 1) {
        bold = true
      } else if (code === 2) {
        dim = true
      } else if (code === 22) {
        bold = false
        dim = false
      } else if (code === 39) {
        colorVar = undefined
      } else if (code in SGR_COLOR_MAP) {
        colorVar = SGR_COLOR_MAP[code]
      }
    }

    lastIndex = match.index + match[0].length
    match = ANSI_SGR_PATTERN.exec(line)
  }

  if (lastIndex < line.length) {
    const rest = stripAnsi(line.slice(lastIndex))
    if (rest) {
      segments.push({ text: rest, colorVar, bold, dim })
    }
  }

  return segments.length > 0 ? segments : [{ text: "" }]
}
