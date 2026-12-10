package biz

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"
)

// NormalizeSlug validates an explicit slug or derives one from fallbackDisplayName.
func NormalizeSlug(raw, fallbackDisplayName, prefix string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		return validateSlug(trimmed)
	}
	base := slugify(fallbackDisplayName)
	if base == "" {
		base = prefix
	}
	suffix := shortSuffix()
	if len(base)+1+len(suffix) > 63 {
		base = strings.TrimRight(base[:63-1-len(suffix)], "-")
	}
	return validateSlug(base + "-" + suffix)
}

func validateSlug(slug string) (string, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if len(slug) < 2 || len(slug) > 63 {
		return "", fmt.Errorf("%w: slug must be between 2 and 63 characters", ErrInvalidArgument)
	}
	if slug[0] == '-' || slug[len(slug)-1] == '-' {
		return "", fmt.Errorf("%w: slug must not start or end with '-'", ErrInvalidArgument)
	}
	for _, r := range slug {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return "", fmt.Errorf("%w: slug may only contain lowercase letters, digits, and '-'", ErrInvalidArgument)
	}
	return slug, nil
}

func slugify(text string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case unicode.IsSpace(r) || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func shortSuffix() string {
	var raw [4]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}
