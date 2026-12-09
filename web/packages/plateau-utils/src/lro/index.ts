import { ApiError, type KratosErrorBody } from "@servora/proto-utils/errors";
import type { ServerStream } from "@servora/proto-utils/transport";
import type {
  CancelOperationRequest,
  GetOperationRequest,
  ListOperationsRequest,
  ListOperationsResponse,
  Operation,
  OperationError,
  OperationState,
  WatchOperationRequest,
} from "../gen/plateau/lro/v1/index.js";

export type {
  CancelOperationRequest,
  GetOperationRequest,
  ListOperationsRequest,
  ListOperationsResponse,
  Operation,
  OperationError,
  OperationState,
  WatchOperationRequest,
};

export interface OperationErrorContext {
  readonly service?: string;
  readonly method?: string;
}

export interface WatchOperationOptions {
  readonly signal?: AbortSignal;
  readonly onUpdate?: (operation: Operation) => void;
}

const TERMINAL_STATES = new Set<OperationState>([
  "OPERATION_STATE_SUCCEEDED",
  "OPERATION_STATE_FAILED",
  "OPERATION_STATE_CANCELLED",
]);

/**
 * Reports whether an operation has reached a terminal lifecycle state
 * (`OPERATION_STATE_SUCCEEDED`, `OPERATION_STATE_FAILED`, or `OPERATION_STATE_CANCELLED`).
 */
export function isTerminalOperation(op: Pick<Operation, "state">): boolean {
  return op.state !== undefined && TERMINAL_STATES.has(op.state);
}

/**
 * Converts a persisted `OperationError` into a standard `ApiError` carrying a
 * Kratos-compatible `responseBody`, allowing `classifyApiError` and domain error
 * guards to process async LRO failures identically to synchronous HTTP errors.
 */
export function operationErrorToApiError(
  error: OperationError | undefined,
  context: OperationErrorContext = {},
): ApiError {
  const rawCode = error?.code;
  const httpStatus =
    typeof rawCode === "number" &&
    Number.isInteger(rawCode) &&
    rawCode >= 100 &&
    rawCode <= 599
      ? rawCode
      : 500;
  const reason =
    typeof error?.reason === "string" && error.reason.trim().length > 0
      ? error.reason.trim()
      : "UNKNOWN";
  const message =
    typeof error?.message === "string" && error.message.trim().length > 0
      ? error.message
      : `Operation failed (${reason})`;

  const responseBody: KratosErrorBody = {
    code: httpStatus,
    reason,
    message,
    ...(error?.metadata ? { metadata: { ...error.metadata } } : {}),
  };

  return new ApiError({
    kind: "http",
    httpStatus,
    message,
    responseBody,
    service: context.service ?? "lro",
    method: context.method ?? "WatchOperation",
  });
}

/**
 * Subscribes to an operation's SSE `ServerStream`, delivers every received
 * snapshot to `options.onUpdate`, automatically closes the stream upon reaching
 * a terminal state, and resolves with the final `Operation`.
 */
export function watchOperation<TRequest = WatchOperationRequest>(
  openStream: (request: TRequest) => ServerStream<Operation>,
  request: TRequest,
  options: WatchOperationOptions = {},
): Promise<Operation> {
  return new Promise<Operation>((resolve, reject) => {
    const makeCancelError = (): ApiError =>
      new ApiError({
        kind: "cancelled",
        message: "LRO 订阅已取消",
        service: "lro",
        method: "WatchOperation",
        cause: options.signal?.reason,
      });

    if (options.signal?.aborted) {
      reject(makeCancelError());
      return;
    }

    let stream: ServerStream<Operation>;
    try {
      stream = openStream(request);
    } catch (error) {
      reject(error);
      return;
    }

    let settled = false;
    let offEvent: (() => void) | undefined;

    const cleanup = (): void => {
      options.signal?.removeEventListener("abort", onAbort);
      offEvent?.();
      offEvent = undefined;
      stream.close();
    };

    const onAbort = (): void => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(makeCancelError());
    };

    options.signal?.addEventListener("abort", onAbort, { once: true });

    offEvent = stream.onEvent((operation) => {
      if (settled) return;
      options.onUpdate?.(operation);
      if (!isTerminalOperation(operation)) return;

      settled = true;
      cleanup();
      resolve(operation);
    });

    stream.onError((error) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(error);
    });
  });
}
