import assert from "node:assert/strict"
import test from "node:test"
import type { LogEntry, Revision } from "@plateau/api/plateau/cloudrun/v1"
import type { ServerStream } from "@servora/proto-utils/transport"

import { LogBuffer } from "./log-buffer.ts"
import { revisionLogRequest, subscribeRevisionLogs } from "./revision-log-stream.ts"

test("raw view and export preserve line boundaries and remove control sequences from application text", () => {
  const sample = ["Error: startup", "\tat load()  ", "", "\t\tat main()", "   ", "\x1b[31mfailed\x1b[0m\x1b]0;ignored\x07\u202e"]
  const expected = "Error: startup\n\tat load()  \n\n\t\tat main()\n   \nfailed\n"
  for (const messages of [sample, [sample.join("\r\n") + "\r\n"]]) {
    const buffer = new LogBuffer()
    for (const message of messages) buffer.append({ message, podName: "pod-1" })
    assert.equal(buffer.toPlainText(), expected)
    assert.equal(buffer.flush("raw").output, expected.replaceAll("\n", "\r\n"))
  }
  const buffer = new LogBuffer()
  buffer.append({
    timestamp: "2026-12-12T10:01:02Z\r",
    podName: "pod-1\x1b[2J\t\n",
    message: "\x1b[31m失败\x1b[0m\x1b]52;c;secret\x07\r\n\x00\b\x9b2J\x1b]8;;url\x1b\\链接\x9d8;;\x9c\u202e!" +
      "\x1bPuser data\x1b\\\x1b(0\x1b_ignored\x1b\\\x1b[?25l192.168.194.61:8012",
  })
  assert.equal(buffer.toPlainText(), "失败\n链接!192.168.194.61:8012\n")
  assert.match(buffer.flush("full").output, /2026-12-12T10:01:02Z +pod-1 /)
})

test("continuous output is painted before eviction, even when a burst exceeds both replay limits", ({ mock }) => {
  mock.timers.enable({ apis: ["setTimeout"] })
  const buffer = new LogBuffer()
  const batches: string[] = []
  let emit!: (entry: LogEntry) => void
  const close = subscribeRevisionLogs({
    onEvent(listener) { emit = listener; return mock.fn() },
    onError: mock.fn(), close: mock.fn(),
  }, buffer, () => batches.push(buffer.flush("raw").output), assert.fail)
  for (let i = 0; i < 2200; i++) emit({ uid: `${i}`, message: `line ${i}` })
  mock.timers.runAll()
  assert.ok(batches.every((batch) => batch.split("\n").length <= 129))
  assert.equal(batches.join(""), Array.from({ length: 2200 }, (_, i) => `line ${i}\r\n`).join(""))
  assert.equal(buffer.toPlainText().split("\n")[0], "line 200")
  const message = "云".repeat(80_000)
  for (let i = 0; i < 35; i++) emit({ uid: `big-${i}`, message: `${i} ${message}` })
  mock.timers.runAll()
  assert.equal(batches.join("").split(message).length, 36)
  assert.ok(Buffer.byteLength(buffer.toPlainText()) <= 8 * 1024 * 1024)
  assert.ok(buffer.toPlainText().startsWith("1 云"))
  close()
})

test("older pages prepend once, live overlap is ignored, and late entries only annotate readable output", () => {
  const buffer = new LogBuffer()
  const first = {
    uid: "a", timestamp: "2026-12-15T10:05:00.000000001Z", podUid: "abcd1", podName: "web-a",
    stream: "LOG_STREAM_STDOUT", message: "same",
  } satisfies LogEntry
  buffer.append(first)
  buffer.append({ ...first, uid: "b" })
  buffer.append(first)
  assert.equal(buffer.flush("raw").output, "same\r\nsame\r\n")
  buffer.append({ ...first, uid: "c", timestamp: "2026-12-15T10:05:00Z", podUid: "abcd2",
    podName: "web-b", message: "late", stream: "LOG_STREAM_STDERR" })
  buffer.prepend([{ ...first, uid: "d", message: "earlier", timestamp: "2026-12-15T10:01:00Z" }, first])
  assert.equal(buffer.flush().output, "earlier\r\nsame\r\nsame\r\nlate\r\n")
  const readable = buffer.flush("readable").output
  assert.match(readable, /10:05:00 +abcd1 +stdout/)
  assert.match(readable, /10:05:00 +abcd2 +stderr +补入/)
  assert.equal(readable.split("补入").length, 2)
  assert.ok(buffer.flush("full").output.includes("web-b"))
  assert.equal(buffer.flush("raw").output, "earlier\r\nsame\r\nsame\r\nlate\r\n")
  assert.equal(buffer.toPlainText(), "earlier\nsame\nsame\nlate\n")
})

test("matching is case-sensitive on the body and scoped to instance UID across same-name replacement", () => {
  const buffer = new LogBuffer()
  buffer.reset({ keyword: "Error ", podUid: "old" })
  buffer.append({ podUid: "old", podName: "Error service", message: "ready" })
  buffer.append({ podUid: "old", message: "error timeout" })
  buffer.append({ podUid: "old", message: "Error" })
  buffer.append({ podUid: "old", podName: "web", message: "Error timeout" })
  buffer.append({ podUid: "new", podName: "web", message: "Error restart" })
  assert.equal(buffer.flush("raw").output, "Error timeout\r\n")
  assert.equal(buffer.toPlainText(), "Error timeout\n")
  buffer.clear()
  assert.deepEqual(buffer.flush().pods.map(({ uid }) => uid), ["old"])
  assert.equal(buffer.toPlainText(), "")
})

test("idle revisions can follow new instances, while closed time ranges only query history", () => {
  const name = "projects/p/locations/east/services/web/revisions/web-001"
  const idle: Revision = { name, deployment: { phase: "DEPLOYMENT_PHASE_SCALED_TO_ZERO" } }
  const filter = { podUid: "original", keyword: "x", startTime: "2026-12-10T10:01:02Z" }
  assert.deepEqual(revisionLogRequest(idle, filter, false), {
    name, ...filter, tailLines: 100, follow: true, previous: false,
  })
  assert.equal(revisionLogRequest(idle, { ...filter, endTime: "2026-12-11T10:01:02Z" }, false), undefined)
  assert.deepEqual(revisionLogRequest(idle, filter, true), {
    name, ...filter, tailLines: 2000, follow: false, previous: true,
  })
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
  assert.equal(buffer.toPlainText(), "first\nsecond\n")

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
  assert.equal(buffer.toPlainText(), "current\n")
  assert.equal(output.length, 2)
  current.close()
  assert.equal(old.closed.mock.callCount(), 1)
  assert.equal(current.closed.mock.callCount(), 1)
})

test("a full replay window still opens older history, keeps unwritten live output and bounds pod tracking", () => {
  const buffer = new LogBuffer()
  for (let i = 0; i < 2000; i++) buffer.append({ uid: `${i}`, message: `row ${i}` })
  buffer.flush("raw")
  buffer.append({ uid: "live", message: "new arrival" })
  buffer.prepend([{ uid: "page", message: "older history" }])
  const output = buffer.flush().output
  assert.ok(output.startsWith("older history\r\n"))
  assert.ok(output.endsWith("new arrival\r\n"))
  assert.equal(buffer.toPlainText().split("\n").length, 2001)
  buffer.reset({})
  for (let i = 0; i <= 2000; i++) buffer.append({ uid: `pod-${i}`, podUid: `${i}`, message: "ok" })
  const { pods, truncated } = buffer.flush()
  assert.ok(truncated)
  assert.equal(pods.length, 2000)
  buffer.reset()
  assert.deepEqual(buffer.flush().pods, [])
})

test("清屏后恢复追踪不重放已清除的行，重新查询仍能回看", () => {
  const buffer = new LogBuffer()
  const old = { uid: "1", message: "same" }
  buffer.append(old)
  buffer.flush()
  buffer.clear()
  buffer.append(old)
  buffer.append({ ...old, uid: "2" })
  assert.equal(buffer.flush("raw").output, "same\r\n")
  assert.equal(buffer.toPlainText(), "same\n")
  buffer.reset({})
  buffer.append(old)
  assert.equal(buffer.toPlainText(), "same\n")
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
  assert.equal(buffer.toPlainText(), "after clear\n")
  close()
})
