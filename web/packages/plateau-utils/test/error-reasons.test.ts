import assert from "node:assert/strict";
import { test } from "node:test";
import {
  isLroErrorReason,
  LroErrorReason,
} from "@horonlee/plateau-utils/error-reasons/plateau/lro/v1/errors";

const expectedLroReasons = {
  LRO_ERROR_REASON_UNSPECIFIED: "LRO_ERROR_REASON_UNSPECIFIED",
  LRO_ERROR_REASON_OPERATION_NOT_FOUND: "LRO_ERROR_REASON_OPERATION_NOT_FOUND",
  LRO_ERROR_REASON_REQUEST_ID_CONFLICT: "LRO_ERROR_REASON_REQUEST_ID_CONFLICT",
  LRO_ERROR_REASON_INVALID_OPERATION_SCOPE:
    "LRO_ERROR_REASON_INVALID_OPERATION_SCOPE",
} as const;

function narrowLroReason(value: unknown): LroErrorReason | undefined {
  if (isLroErrorReason(value)) {
    const narrowed: LroErrorReason = value;
    return narrowed;
  }
  return undefined;
}

test("error-reasons 子路径导出完整的 LRO 运行时枚举和收窄守卫", () => {
  assert.deepEqual(LroErrorReason, expectedLroReasons);

  for (const reason of Object.values(expectedLroReasons)) {
    assert.equal(isLroErrorReason(reason), true);
    assert.equal(narrowLroReason(reason), reason);
  }
});

test("错误原因守卫拒绝非枚举值与原型链属性", () => {
  const invalidReasons: unknown[] = [
    "LRO_ERROR_REASON_UNKNOWN",
    "lro_error_reason_operation_not_found",
    "toString",
    null,
    500,
    {},
  ];

  for (const reason of invalidReasons) {
    assert.equal(isLroErrorReason(reason), false);
    assert.equal(narrowLroReason(reason), undefined);
  }
});

test("已迁回 @servora/proto-utils 的子路径与内部生成目录均拒绝从 @horonlee/plateau-utils 导出", async () => {
  const hiddenPaths = [
    "@horonlee/plateau-utils/client",
    "@horonlee/plateau-utils/crud",
    "@horonlee/plateau-utils/dist/gen/plateau/lro/v1/errors.errors.js",
    "@horonlee/plateau-utils/src/gen/plateau/lro/v1/errors.errors.ts",
  ];

  for (const specifier of hiddenPaths) {
    await assert.rejects(
      import(specifier),
      (error: unknown) =>
        typeof error === "object" &&
        error !== null &&
        "code" in error &&
        error.code === "ERR_PACKAGE_PATH_NOT_EXPORTED",
    );
  }
});

test("全部留守公开子路径均可正常动态解析", async () => {
  const [root, lro, lroErrors] = await Promise.all([
    import("@horonlee/plateau-utils"),
    import("@horonlee/plateau-utils/lro"),
    import("@horonlee/plateau-utils/error-reasons/plateau/lro/v1/errors"),
  ]);

  assert.equal(typeof root.watchOperation, "function");
  assert.equal(typeof lro.watchOperation, "function");
  assert.equal(typeof lroErrors.isLroErrorReason, "function");
});
