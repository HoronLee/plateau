import assert from "node:assert/strict"
import { describe, it } from "node:test"

import { tokenizeYamlLines } from "./yaml-highlight.ts"

describe("tokenizeYamlLines", () => {
  it("tokenizes multi-document Kubernetes YAML with Catppuccin Latte and Mocha CSS variables", () => {
    const sample = [
      "apiVersion: apps/v1",
      "kind: Deployment",
      "# Secret mask check",
      "data:",
      "  API_KEY: <redacted>",
      "---",
      "apiVersion: v1",
      "kind: Service",
    ].join("\n")

    const lines = tokenizeYamlLines(sample)
    assert.equal(lines.length, 8)

    const reconstructed = lines
      .map((line) => line.map((span) => span.content).join(""))
      .join("\n")
    assert.equal(reconstructed, sample)

    const hasDualThemeColors = lines.some((line) =>
      line.some(
        (span) =>
          Boolean(span.style["--shiki-light"]) &&
          Boolean(span.style["--shiki-dark"])
      )
    )
    assert.equal(hasDualThemeColors, true)
  })

  it("returns empty array for empty input", () => {
    assert.deepEqual(tokenizeYamlLines(""), [])
  })
})
