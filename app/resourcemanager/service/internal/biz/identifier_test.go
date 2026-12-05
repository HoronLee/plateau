package biz_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
)

func TestNormalizeSlug(t *testing.T) {
	t.Run("explicit valid slug trimmed and lowercased", func(t *testing.T) {
		got, err := biz.NormalizeSlug("  Acme-Core-01  ", "Ignored", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if got != "acme-core-01" {
			t.Fatalf("NormalizeSlug() = %q, want acme-core-01", got)
		}
	})

	t.Run("explicit invalid slugs rejected", func(t *testing.T) {
		invalid := []string{
			"a",
			strings.Repeat("a", 64),
			"-leading",
			"trailing-",
			"has_underscore",
			"has/slash",
			"has space",
			"中文组织",
		}
		for _, raw := range invalid {
			if got, err := biz.NormalizeSlug(raw, "Fallback", "org"); !errors.Is(err, biz.ErrInvalidArgument) {
				t.Fatalf("NormalizeSlug(%q) = (%q, %v), want ErrInvalidArgument", raw, got, err)
			}
		}
	})

	suffixPattern := regexp.MustCompile(`^[a-z0-9-]+-[0-9a-f]{8}$`)

	t.Run("derived from ASCII display name", func(t *testing.T) {
		got, err := biz.NormalizeSlug("", "  Acme Corp_Platform.01  ", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if !strings.HasPrefix(got, "acme-corp-platform-01-") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug() = %q, want prefix acme-corp-platform-01- with 8-hex suffix", got)
		}
	})

	t.Run("derived from non-ASCII display name uses prefix", func(t *testing.T) {
		got, err := biz.NormalizeSlug("", "中文研发团队", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if !strings.HasPrefix(got, "org-") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug() = %q, want org-<8hex>", got)
		}
	})

	t.Run("derived from overly long display name truncated cleanly", func(t *testing.T) {
		longName := strings.Repeat("alpha-", 15)
		got, err := biz.NormalizeSlug("", longName, "proj")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if len(got) > 63 || strings.Contains(got, "--") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug(long) = %q (len=%d), invalid truncated slug", got, len(got))
		}
	})
}
