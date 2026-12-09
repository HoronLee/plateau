import assert from "node:assert/strict";
import { test } from "node:test";
import { classifyApiError } from "@horonlee/plateau-utils/client";
import { LroErrorReason } from "@horonlee/plateau-utils/error-reasons/plateau/lro/v1/errors";
import * as lroExports from "@horonlee/plateau-utils/lro";
import {
  isTerminalOperation,
  type Operation,
  operationErrorToApiError,
  watchOperation,
} from "@horonlee/plateau-utils/lro";
import { ApiError } from "@servora/proto-utils/errors";
import type { ServerStream } from "@servora/proto-utils/transport";

class FakeOperationStream implements ServerStream<Operation> {
  closed = false;
  private readonly listeners = new Set<(op: Operation) => void>();
  private errorHandler?: (error: Error) => void;

  onEvent(listener: (op: Operation) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  onError(handler: (error: Error) => void): void {
    this.errorHandler = handler;
  }

  close(): void {
    this.closed = true;
    this.listeners.clear();
  }

  emit(op: Operation): void {
    if (this.closed) return;
    for (const listener of [...this.listeners]) {
      listener(op);
    }
  }

  fail(error: Error): void {
    if (this.closed) return;
    this.errorHandler?.(error);
  }
}

test("./lro 子路径仅导出 3 个正交运行时函数", () => {
  assert.deepEqual(Object.keys(lroExports).sort(), [
    "isTerminalOperation",
    "operationErrorToApiError",
    "watchOperation",
  ]);
});

test("isTerminalOperation 精确区分五态生命周期与缺省状态", () => {
  assert.equal(isTerminalOperation({}), false);
  assert.equal(
    isTerminalOperation({ state: "OPERATION_STATE_UNSPECIFIED" }),
    false,
  );
  assert.equal(
    isTerminalOperation({ state: "OPERATION_STATE_PENDING" }),
    false,
  );
  assert.equal(
    isTerminalOperation({ state: "OPERATION_STATE_RUNNING" }),
    false,
  );
  assert.equal(
    isTerminalOperation({ state: "OPERATION_STATE_SUCCEEDED" }),
    true,
  );
  assert.equal(isTerminalOperation({ state: "OPERATION_STATE_FAILED" }), true);
  assert.equal(
    isTerminalOperation({ state: "OPERATION_STATE_CANCELLED" }),
    true,
  );
});

test("operationErrorToApiError 生成与 classifyApiError 无缝对齐的 ApiError", () => {
  const apiErr = operationErrorToApiError(
    {
      code: 409,
      reason: LroErrorReason.LRO_ERROR_REASON_REQUEST_ID_CONFLICT,
      message: "request_id conflict",
      metadata: { target: "projects/p1/instances/db-1" },
    },
    { service: "cloudsql", method: "CreateInstance" },
  );

  assert.equal(apiErr instanceof ApiError, true);
  assert.equal(apiErr.kind, "http");
  assert.equal(apiErr.httpStatus, 409);
  assert.equal(apiErr.service, "cloudsql");
  assert.equal(apiErr.method, "CreateInstance");

  const classified = classifyApiError(apiErr);
  assert.equal(classified.kind, "http");
  assert.equal(classified.httpStatus, 409);
  assert.equal(classified.isLroError, true);
  assert.equal(
    classified.lroReason,
    LroErrorReason.LRO_ERROR_REASON_REQUEST_ID_CONFLICT,
  );
  assert.equal(classified.serverMessage, "request_id conflict");
  assert.deepEqual(classified.metadata, {
    target: "projects/p1/instances/db-1",
  });

  const fallback = operationErrorToApiError(undefined);
  assert.equal(fallback.httpStatus, 500);
  assert.equal(classifyApiError(fallback).reason, "UNKNOWN");
});

test("watchOperation 推送进度帧并在终态自动关流", async () => {
  const stream = new FakeOperationStream();
  const updates: Operation[] = [];

  const promise = watchOperation(
    (req) => {
      assert.equal(req.name, "projects/p1/operations/op-1");
      return stream;
    },
    { name: "projects/p1/operations/op-1" },
    {
      onUpdate: (op) => updates.push(op),
    },
  );

  stream.emit({
    name: "projects/p1/operations/op-1",
    state: "OPERATION_STATE_PENDING",
  });
  assert.equal(stream.closed, false);

  stream.emit({
    name: "projects/p1/operations/op-1",
    state: "OPERATION_STATE_RUNNING",
    stage: "restoring",
    progressPercent: 60,
  });
  assert.equal(stream.closed, false);

  stream.emit({
    name: "projects/p1/operations/op-1",
    state: "OPERATION_STATE_SUCCEEDED",
    progressPercent: 100,
  });
  assert.equal(stream.closed, true);

  // Subsequent stray frames after close are ignored.
  stream.emit({
    name: "projects/p1/operations/op-1",
    state: "OPERATION_STATE_CANCELLED",
  });

  const finalOp = await promise;
  assert.equal(finalOp.state, "OPERATION_STATE_SUCCEEDED");
  assert.equal(updates.length, 3);
});

test("watchOperation 在 FAILED 终态正常关流并可交由 operationErrorToApiError 转为 ApiError", async () => {
  const resolveStream = new FakeOperationStream();
  const resolvedPromise = watchOperation(
    () => resolveStream,
    { name: "operations/op-fail-1" },
  );
  resolveStream.emit({
    name: "operations/op-fail-1",
    state: "OPERATION_STATE_FAILED",
    error: { code: 400, reason: "QUOTA_EXCEEDED", message: "quota exceeded" },
  });
  const failedOp = await resolvedPromise;
  assert.equal(failedOp.state, "OPERATION_STATE_FAILED");
  assert.equal(resolveStream.closed, true);

  const apiErr = operationErrorToApiError(failedOp.error, {
    service: "compute",
    method: "CreateVM",
  });
  assert.equal(apiErr.httpStatus, 400);
  assert.equal(apiErr.service, "compute");
  assert.equal(classifyApiError(apiErr).reason, "QUOTA_EXCEEDED");
});

test("watchOperation 处理流错误与 AbortSignal 取消并释放连接", async () => {
  const errStream = new FakeOperationStream();
  const errPromise = watchOperation(() => errStream, { name: "operations/op-e" });
  errStream.fail(new Error("network reset"));
  await assert.rejects(errPromise, /network reset/);
  assert.equal(errStream.closed, true);

  const preAborted = new AbortController();
  preAborted.abort();
  let opened = false;
  await assert.rejects(
    watchOperation(
      () => {
        opened = true;
        return new FakeOperationStream();
      },
      { name: "operations/op-pre" },
      { signal: preAborted.signal },
    ),
    (err: unknown) => err instanceof ApiError && err.kind === "cancelled",
  );
  assert.equal(opened, false);

  const activeController = new AbortController();
  const activeStream = new FakeOperationStream();
  const activePromise = watchOperation(
    () => activeStream,
    { name: "operations/op-mid" },
    { signal: activeController.signal },
  );
  activeStream.emit({
    name: "operations/op-mid",
    state: "OPERATION_STATE_RUNNING",
  });
  activeController.abort();
  await assert.rejects(
    activePromise,
    (err: unknown) => err instanceof ApiError && err.kind === "cancelled",
  );
  assert.equal(activeStream.closed, true);
});
