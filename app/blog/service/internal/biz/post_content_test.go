package biz

import (
	"strings"
	"testing"
)

func TestNormalizeSlug(t *testing.T) {
	if got := NormalizeSlug("  Plateau OpenFGA_Design 2026! ", "post"); got != "plateau-openfga-design-2026" {
		t.Fatalf("NormalizeSlug ASCII = %q, want plateau-openfga-design-2026", got)
	}
	fallback := NormalizeSlug("纯中文标题无英文", "post")
	if !strings.HasPrefix(fallback, "post-") || len(fallback) <= len("post-") {
		t.Fatalf("NormalizeSlug CJK fallback = %q, want post-<hex>", fallback)
	}
}

func TestDeriveContentMeta(t *testing.T) {
	md := "::alert{type=\"info\"}\n这是提示内容\n::\n\n# 标题\n\n这里是一段包含 **加粗** 与 :badge[标签] 的中文技术正文，以及 [链接文字](https://example.com)。\n\n```go\nfunc ignoredCode() {}\n```"
	meta := DeriveContentMeta(md, "")
	if strings.Contains(meta.PlainContent, "ignoredCode") || strings.Contains(meta.PlainContent, "::alert") {
		t.Fatalf("PlainContent leaked code/MDC directives: %q", meta.PlainContent)
	}
	if !strings.Contains(meta.PlainContent, "链接文字") {
		t.Fatalf("PlainContent lost link label: %q", meta.PlainContent)
	}
	if meta.WordCount == 0 || meta.ReadingTimeMinutes < 1 || meta.Summary == "" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
}
