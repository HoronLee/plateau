import type { ListRevisionLogsRequest, LogEntry } from "@plateau/api/plateau/cloudrun/v1"

export const MAX_LOG_LINES = 2000
const MAX_LOG_BYTES = 8 * 1024 * 1024
const encoder = new TextEncoder()
const scratch = new Uint8Array(256 * 1024)

// OSC, DCS, SOS, PM and APC have a payload. Remove it through BEL/ST, before stripping C0/C1.
const commands = new RegExp(String.raw`(?:\x1b[\]PX^_]|[\x90\x98\x9d-\x9f])[\s\S]*?(?:\x07|\x1b\\|\x9c|$)|(?:\x1b\[|\x9b)[0-?]*[ -/]*[@-~]?|\x1b[ -/]*[0-~]`, "g")
const controls = /[\p{Cc}\p{Bidi_Control}\p{Zl}\p{Zp}]/gu
const bodyControls = /(?![\n\t])[\p{Cc}\p{Bidi_Control}\p{Zl}\p{Zp}]/gu

function sanitizeMetadata(value = "") {
  return value.replace(commands, "").replace(controls, "")
}

function sanitizeLogBody(value = "") {
  const text = value.replace(commands, "").replaceAll("\r\n", "\n").replace(bodyControls, "")
  return text.endsWith("\n") ? text : `${text}\n`
}

function byteLength(text: string) {
  let bytes = 0
  while (text.length) {
    const { read, written } = encoder.encodeInto(text, scratch)
    bytes += written
    if (read === text.length) break
    text = text.slice(read)
  }
  return bytes
}

export type LogView = "readable" | "full" | "raw"

type Row = {
  uid?: string
  timestamp: string
  podUid: string
  podName: string
  stream: string
  text: string
  bytes: number
  lines: number
  late: boolean
}

export type LogFilter = Pick<ListRevisionLogsRequest, "keyword" | "podUid" | "startTime" | "endTime">

export type LogSummary = {
  total: number
  truncated: boolean
  pods: { uid: string; name: string; label: string }[]
}

export class LogBuffer {
  private rows: Row[] = []
  private ids = new Set<string>()
  private pods = new Map<string, string>()
  private labels = new Map<string, string>()
  private labelLength = 4
  private latest = ""
  private bytes = 0
  private lines = 0
  private cursor = 0
  private pendingBytes = 0
  private pendingLines = 0
  private view: LogView = "readable"
  private redraw = true
  private podOptions?: LogSummary["pods"]
  private filter: LogFilter = {}
  private truncated = false

  private rememberPod(uid: string, name: string) {
    if (!uid || this.pods.get(uid) === name) return
    if (!name && this.pods.has(uid)) return
    this.pods.set(uid, name)
    if (this.pods.size > MAX_LOG_LINES) {
      const first = this.pods.keys().next().value!
      this.pods.delete(first)
      this.labels.delete(first.slice(0, this.labelLength))
      this.truncated = true
    }
    this.podOptions = undefined
    let label = uid.slice(0, this.labelLength)
    while (this.labels.has(label) && this.labels.get(label) !== uid) {
      this.labelLength++
      this.labels.clear()
      for (const id of this.pods.keys()) {
        const key = id.slice(0, this.labelLength)
        if (this.labels.has(key)) break
        this.labels.set(key, id)
      }
      label = uid.slice(0, this.labelLength)
      if (this.view === "readable") this.redraw = true
    }
    this.labels.set(label, uid)
  }

  private row(entry: LogEntry, live: boolean): Row | undefined {
    const { uid, stream } = entry
    if (uid && this.ids.has(uid)) return
    if (this.filter.podUid && entry.podUid !== this.filter.podUid) return
    const text = sanitizeLogBody(entry.message)
    if (this.filter.keyword && !text.includes(this.filter.keyword)) return
    const timestamp = sanitizeMetadata(entry.timestamp)
    const podUid = sanitizeMetadata(entry.podUid)
    const podName = sanitizeMetadata(entry.podName)
    this.rememberPod(podUid, podName)
    if (uid) this.ids.add(uid)
    // ProtoJSON produces UTC with 0, 3, 6 or 9 fractional digits. Keep nanosecond ordering.
    const time = timestamp.replace(/Z$/, "")
    const late = live && time !== "" && time < this.latest
    if (time > this.latest) this.latest = time
    let lines = 0
    for (let i = text.indexOf("\n"); i !== -1; i = text.indexOf("\n", i + 1)) lines++
    const bytes = byteLength(text) + timestamp.length + podUid.length + podName.length + (uid?.length ?? 0)
    this.bytes += bytes
    this.lines += lines
    return {
      uid, timestamp, podUid, podName, text, bytes, lines, late,
      stream: stream === "LOG_STREAM_STDOUT" ? "stdout" : stream === "LOG_STREAM_STDERR" ? "stderr" : "未知",
    }
  }

  append(entry: LogEntry) {
    const row = this.row(entry, true)
    if (!row) return
    this.rows.push(row)
    this.pendingBytes += row.bytes
    this.pendingLines += row.lines
  }

  prepend(entries: LogEntry[]) {
    const older: Row[] = []
    for (const entry of entries) {
      const row = this.row(entry, false)
      if (row) older.push(row)
    }
    if (!older.length) return
    this.rows.unshift(...older)
    this.cursor += older.length
    this.redraw = true
    this.trim(true)
  }

  private trim(older: boolean) {
    // Only evict rows already handed to the terminal. A page may cross a live batch.
    let removedCount = 0
    while (this.cursor && (this.lines > MAX_LOG_LINES || this.bytes > MAX_LOG_BYTES)) {
      const removed = this.rows[older ? this.cursor - 1 : removedCount]
      removedCount++
      if (removed.uid) this.ids.delete(removed.uid)
      this.bytes -= removed.bytes
      this.lines -= removed.lines
      this.cursor--
      this.truncated = true
    }
    if (removedCount) this.rows.splice(older ? this.cursor : 0, removedCount)
  }

  clear() {
    this.rows.length = 0
    // A resumed Watch replays the tail. Keep only recent identities until the next query.
    while (this.ids.size > MAX_LOG_LINES) this.ids.delete(this.ids.keys().next().value!)
    this.bytes = this.lines = this.cursor = this.pendingBytes = this.pendingLines = 0
    this.latest = ""
    this.truncated = false
    this.redraw = true
  }

  reset(filter?: LogFilter) {
    this.ids.clear()
    this.clear()
    if (!filter) {
      this.pods.clear()
      this.labels.clear()
      this.podOptions = undefined
      this.labelLength = 4
    }
    this.filter = filter ?? {}
  }

  get hasPending() {
    return this.cursor < this.rows.length
  }

  get batchFull() {
    return this.pendingLines >= 128 || this.pendingBytes >= scratch.length
  }

  discardPending() {
    while (this.rows.length > this.cursor) {
      const removed = this.rows.pop()!
      if (removed.uid) this.ids.delete(removed.uid)
    }
    this.bytes -= this.pendingBytes
    this.lines -= this.pendingLines
    this.pendingBytes = this.pendingLines = 0
  }

  private format(row: Row, view: LogView) {
    const text = row.text.replaceAll("\n", "\r\n")
    if (view === "raw") return text
    const time = view === "full" ? row.timestamp : row.timestamp.slice(11, 19)
    const pod = view === "full" ? row.podName || row.podUid : row.podUid.slice(0, this.labelLength)
    return `\x1b[34m${time}  ${pod}  ${row.stream}${row.late ? "  补入" : ""}\x1b[0m  ${text}`
  }

  flush(view: LogView = this.view) {
    const reset = this.redraw || this.view !== view
    this.redraw = false
    this.view = view
    if (reset) this.cursor = 0
    const batch: string[] = []
    for (; this.cursor < this.rows.length; this.cursor++) batch.push(this.format(this.rows[this.cursor], view))
    // Commit after formatting: a burst can exceed the replay window before the browser paints.
    this.trim(false)
    this.pendingBytes = this.pendingLines = 0
    return {
      reset, output: batch.join(""), total: this.rows.length, truncated: this.truncated,
      pods: this.podOptions ??= Array.from(this.pods, ([uid, name]) => ({ uid, name, label: uid.slice(0, this.labelLength) })),
    }
  }

  toPlainText() {
    return this.rows.map(({ text }) => text).join("")
  }
}
