import assert from "node:assert/strict"
import test from "node:test"
import type { LogEntry, Revision } from "@plateau/api/plateau/cloudrun/v1"
import type { ServerStream } from "@servora/proto-utils/transport"

import { LogBuffer } from "./log-buffer.ts"
import { revisionLogRequest, revisionLogTarget, subscribeRevisionLogs } from "./revision-log-stream.ts"

test("display and download use the same safe text, with only a trusted colored prefix", () => {
  const buffer = new LogBuffer()
  buffer.append({
    timestamp: "2026-12-12T10:01:02Z\r",
    podName: "pod-1\x1b[2J",
    message: "\x1b[31m失败\x1b[0m\x1b]52;c;secret\x07\r\n\x00\b\x9b2J\x1b]8;;url\x1b\\链接\x9d8;;\x9c\u202e!",
  })

  const prefix = "2026-12-12T10:01:02Z [pod-1]"
  assert.equal(buffer.download(), `${prefix} 失败链接!\n`)
  assert.equal(buffer.flush().output, `\x1b[34m${prefix}\x1b[0m 失败链接!\r\n`)
})

test("only the newest 2000 entries fitting in 8 MiB of UTF-8 survive before the first paint", () => {
  const buffer = new LogBuffer()
  for (let index = 0; index <= 2000; index++) buffer.append({ message: `line ${index}` })
  const lines = buffer.download().trimEnd().split("\n")
  assert.equal(lines.length, 2000)
  assert.match(lines[0], /line 1$/)
  assert.match(lines.at(-1)!, /line 2000$/)

  const message = "云".repeat(80_000)
  for (let index = 0; index < 35; index++) buffer.append({ podName: `pod-${index}`, message })
  const text = buffer.download()
  assert.ok(Buffer.byteLength(text) <= 8 * 1024 * 1024)
  assert.equal(text.match(/\[pod-\d+\]/g)?.length, 34)
  assert.ok(text.startsWith(" [pod-1]"))
  assert.ok(!buffer.flush().output.includes("line 2000"))
})

test("filtering replays only matches, clearing drops pending text and preserves observed pods", () => {
  const buffer = new LogBuffer()
  buffer.append({ podName: "one", message: "INFO ready" })
  buffer.append({ podName: "two", message: "Error: timeout" })
  buffer.append({ podName: "one", message: "info again" })
  assert.equal(buffer.flush().matches, 3)
  assert.equal(buffer.flush().output, "")
  const filtered = buffer.flush("ERROR")
  assert.equal(filtered.reset, true)
  assert.equal(filtered.matches, 1)
  assert.ok(!filtered.output.includes("ready"))
  assert.equal(buffer.download(), " [two] Error: timeout\n")
  buffer.append({ podName: "two", message: "error again" })
  const batch = buffer.flush("ERROR")
  assert.equal(batch.reset, false)
  assert.equal(batch.matches, 2)
  assert.ok(!batch.output.includes("timeout"))
  assert.equal(buffer.flush("unmatched").matches, 0)
  assert.equal(buffer.download(), "")
  buffer.append({ podName: "three", message: "pending" })
  buffer.clear()
  const cleared = buffer.flush()
  assert.equal(cleared.reset, true)
  assert.equal(cleared.output, "")
  assert.equal(buffer.download(), "")
  assert.deepEqual(cleared.pods, ["one", "two", "three"])
  assert.deepEqual(new LogBuffer().flush().pods, [])
})

test("only an explicitly idle ready revision skips live logs, never a cold start or history", () => {
  const name = "projects/p/locations/east/services/web/revisions/web-001"
  const idle: Revision = {
    name,
    active: false,
    conditions: [
      { type: "Ready", status: "CONDITION_STATUS_TRUE" },
      { type: "Active", status: "CONDITION_STATUS_FALSE" },
    ],
  }
  assert.equal(revisionLogRequest(idle), undefined)
  assert.deepEqual(revisionLogRequest(idle, { previous: true, podName: "one", sinceSeconds: 86400 }), {
    name, podName: "one", tailLines: 100, sinceSeconds: 86400, follow: false, previous: true,
  })
  for (const override of [
    { desiredReplicas: 1 }, { actualReplicas: 1 }, { reconciling: true }, { conditions: [] },
    { conditions: [{ type: "Active", status: "CONDITION_STATUS_FALSE" }] },
    { conditions: [idle.conditions![0], { type: "Active", status: "CONDITION_STATUS_UNKNOWN" }] },
  ] satisfies Revision[]) {
    assert.deepEqual(revisionLogRequest({ ...idle, ...override }), {
      name, tailLines: 100, follow: true, previous: false,
    })
  }
})

test("switching streams cancels queued writes, unsubscribes and ignores stale events and errors", ({ mock }) => {
  mock.timers.enable({ apis: ["setTimeout"] })
  const buffer = new LogBuffer()
  const output: string[] = []
  const errors: Error[] = []
  function connect() {
    let emit!: (entry: LogEntry) => void
    let fail!: (error: Error) => void
    const unsubscribe = mock.fn()
    const closed = mock.fn()
    const stream: ServerStream<LogEntry> = {
      onEvent(listener) { emit = listener; return unsubscribe },
      onError(listener) { fail = listener },
      close: closed,
    }
    const close = subscribeRevisionLogs(stream, buffer, () => output.push(buffer.flush().output),
      (error) => errors.push(error))
    return { emit, fail, close, unsubscribe, closed }
  }

  const old = connect()
  old.emit({ podName: "one", message: "first" })
  old.emit({ podName: "one", message: "second" })
  mock.timers.runAll()
  assert.equal(output.length, 1)
  old.emit({ message: "pending" })
  old.close()
  mock.timers.runAll()
  assert.equal(output.length, 1)
  assert.equal(old.unsubscribe.mock.callCount(), 1)
  assert.equal(buffer.download(), " [one] first\n [one] second\n")

  buffer.clear()
  const current = connect()
  old.emit({ message: "late" })
  old.fail(new Error("late failure"))
  current.emit({ podName: "two", message: "cleared" })
  buffer.clear()
  current.emit({ podName: "two", message: "current" })
  mock.timers.runAll()
  const protocolError = new Error("SSE 响应协议无效")
  current.fail(protocolError)
  assert.deepEqual(errors, [protocolError])
  assert.equal(buffer.download(), " [two] current\n")
  assert.equal(output.length, 2)
  current.close()
  assert.equal(old.closed.mock.callCount(), 1)
  assert.equal(current.closed.mock.callCount(), 1)
})

test("links pin a revision within this service and never fall back to the first page", () => {
  const service = "projects/p/locations/east/services/web"
  const latest = { name: `${service}/revisions/web-003` }
  const pages = [{ revisions: [
    { name: "projects/q/locations/east/services/web/revisions/web-001" },
    { name: "projects/p/locations/west/services/web/revisions/web-001" },
    { name: "projects/p/locations/east/services/api/revisions/web-001" },
    latest,
  ] }]
  assert.equal(revisionLogTarget(service, []).name, undefined)
  assert.equal(revisionLogTarget(service, pages).listed, latest)
  const target = revisionLogTarget(service, pages, "web-001")
  assert.equal(target.name, `${service}/revisions/web-001`)
  assert.equal(target.listed, undefined)
  assert.deepEqual(target.ids, ["web-003"])
  const older = { name: target.name }
  assert.equal(revisionLogTarget(service, [...pages, { revisions: [older] }], "web-001").listed, older)
  for (const id of ["", "-", "..", "{revision}", "a/b"]) {
    assert.equal(revisionLogTarget(service, pages, id).name, undefined)
  }
})

test("clear cancels the pending paint without closing the stream or replaying old records", ({ mock }) => {
  mock.timers.enable({ apis: ["setTimeout"] })
  let emit!: (entry: LogEntry) => void
  const buffer = new LogBuffer()
  const paint = mock.fn(() => buffer.flush())
  const close = subscribeRevisionLogs({
    onEvent(listener) { emit = listener; return mock.fn() },
    onError: mock.fn(),
    close: mock.fn(),
  }, buffer, paint, assert.fail)
  emit({ message: "before clear" })
  buffer.clear()
  mock.timers.runAll()
  assert.equal(paint.mock.callCount(), 0)
  emit({ message: "after clear" })
  mock.timers.runAll()
  assert.equal(paint.mock.callCount(), 1)
  assert.equal(buffer.download(), " [] after clear\n")
  close()
})
