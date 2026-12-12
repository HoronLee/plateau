import type { LogEntry } from "@plateau/api/plateau/cloudrun/v1"

export const MAX_LOG_LINES = 2000
const MAX_LOG_BYTES = 8 * 1024 * 1024
const encoder = new TextEncoder()
const escape = "\x1b"
const csi = new RegExp(String.raw`(?:${escape}\[|\x9b)[0-?]*[ -/]*[@-~]`, "g")
const osc = new RegExp(String.raw`(?:${escape}\]|\x9d)[^\p{Cc}]*(?:${escape}\\)?`, "gu")

function safeText(value = "") {
  return value.replace(osc, "").replace(csi, "").replace(/[\p{Cc}\p{Bidi_Control}\p{Zl}\p{Zp}]/gu, "")
}

export class LogBuffer {
  private lines: { text: string; prefixLength: number; bytes: number; receivedAt: number }[] = []
  private pods = new Set<string>()
  private bytes = 0
  private cursor = 0
  private matches = 0
  private keyword = ""
  private redraw = true

  append(entry: LogEntry) {
    const pod = safeText(entry.podName)
    if (pod && pod.length <= 253) this.pods.add(pod)
    const prefix = `${safeText(entry.timestamp)} [${pod}]`
    const text = `${prefix} ${safeText(entry.message)}`
    const bytes = encoder.encode(text).byteLength + 1
    this.lines.push({ text, prefixLength: prefix.length, bytes, receivedAt: Date.now() })
    this.bytes += bytes
    while (this.lines.length > MAX_LOG_LINES || this.bytes > MAX_LOG_BYTES) {
      const removed = this.lines.shift()!
      this.bytes -= removed.bytes
      if (this.cursor > 0) {
        this.cursor--
        if (!this.keyword) this.matches--
        else if (this.includes(removed.text)) this.redraw = true
      }
    }
  }

  clear() {
    this.lines = []
    this.bytes = 0
    this.cursor = 0
    this.redraw = true
  }

  get hasPending() {
    return this.cursor < this.lines.length
  }

  discardPending() {
    for (const line of this.lines.splice(this.cursor)) this.bytes -= line.bytes
  }

  private includes(text: string) {
    return !this.keyword || text.toLowerCase().includes(this.keyword)
  }

  flush(keyword = this.keyword) {
    const search = keyword.trim().toLowerCase()
    const reset = this.redraw || this.keyword !== search
    if (reset) {
      this.keyword = search
      this.cursor = 0
      this.matches = 0
      this.redraw = false
    }
    const batch: string[] = []
    for (; this.cursor < this.lines.length; this.cursor++) {
      const { text, prefixLength } = this.lines[this.cursor]
      if (!this.includes(text)) continue
      this.matches++
      batch.push(`\x1b[34m${text.slice(0, prefixLength)}\x1b[0m${text.slice(prefixLength)}\r\n`)
    }
    return {
      reset, output: batch.join(""), matches: this.matches, total: this.lines.length,
      pods: [...this.pods], receivedAt: this.lines.at(-1)?.receivedAt,
    }
  }

  download() {
    return this.lines.filter(({ text }) => this.includes(text)).map(({ text }) => `${text}\n`).join("")
  }
}
