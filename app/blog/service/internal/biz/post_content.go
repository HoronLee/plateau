package biz

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
)

var (
	fencedCodeBlockRe = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")
	mdcDirectiveRe    = regexp.MustCompile(`(?m)^\s*:{2,}[a-zA-Z0-9_-]*.*$`)
	inlineMdcRe       = regexp.MustCompile(`:[a-zA-Z0-9_-]+(?:\[[^\]]*\])?(?:\{[^}]*\})?`)
	markdownLinkRe    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTagRe         = regexp.MustCompile(`<[^>]+>`)
	headingSymRe      = regexp.MustCompile(`[#*_\x60>~|-]+`)
	whitespaceRe      = regexp.MustCompile(`\s+`)
)

// DerivedContentMeta holds text metrics extracted deterministically from Markdown/Comark source.
type DerivedContentMeta struct {
	PlainContent       string
	Summary            string
	WordCount          int32
	ReadingTimeMinutes int32
}

// DeriveContentMeta strips Markdown/MDC markup to compute plain searchable text, word count,
// estimated reading time (300 CJK chars or 200 Latin words per minute), and fallback summary.
func DeriveContentMeta(markdown, explicitSummary string) DerivedContentMeta {
	withoutCode := fencedCodeBlockRe.ReplaceAllString(markdown, " ")
	withoutBlockMDC := mdcDirectiveRe.ReplaceAllString(withoutCode, " ")
	withoutLinks := markdownLinkRe.ReplaceAllString(withoutBlockMDC, "$1")
	withoutInlineMDC := inlineMdcRe.ReplaceAllString(withoutLinks, " ")
	withoutHTML := htmlTagRe.ReplaceAllString(withoutInlineMDC, " ")
	withoutSymbols := headingSymRe.ReplaceAllString(withoutHTML, " ")
	plain := strings.TrimSpace(whitespaceRe.ReplaceAllString(withoutSymbols, " "))

	var cjkCount int32
	inLatinWord := false
	var latinWords int32
	for _, r := range plain {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			cjkCount++
			inLatinWord = false
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if !inLatinWord {
				latinWords++
				inLatinWord = true
			}
		} else {
			inLatinWord = false
		}
	}

	wordCount := cjkCount + latinWords
	minutes := (cjkCount+299)/300 + (latinWords+199)/200
	if minutes < 1 {
		minutes = 1
	}

	summary := strings.TrimSpace(explicitSummary)
	if summary == "" && plain != "" {
		summary = truncateRunes(plain, 160)
	}

	return DerivedContentMeta{
		PlainContent:       plain,
		Summary:            summary,
		WordCount:          wordCount,
		ReadingTimeMinutes: minutes,
	}
}

func truncateRunes(text string, maxRunes int) string {
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	var count int
	for idx := range text {
		if count == maxRunes {
			return strings.TrimSpace(text[:idx]) + "…"
		}
		count++
	}
	return text
}

// PostStatusToStorage maps a proto PostStatus enum to canonical storage string.
func PostStatusToStorage(status blogpostv1.PostStatus) (string, error) {
	switch status {
	case blogpostv1.PostStatus_POST_STATUS_DRAFT:
		return PostStatusDraft, nil
	case blogpostv1.PostStatus_POST_STATUS_PUBLISHED:
		return PostStatusPublished, nil
	case blogpostv1.PostStatus_POST_STATUS_ARCHIVED:
		return PostStatusArchived, nil
	default:
		return "", fmt.Errorf("%w: unsupported post status %v", ErrInvalidArgument, status)
	}
}

// PostStatusFromStorage maps a canonical storage status string to proto PostStatus.
func PostStatusFromStorage(status string) (blogpostv1.PostStatus, error) {
	switch status {
	case PostStatusDraft:
		return blogpostv1.PostStatus_POST_STATUS_DRAFT, nil
	case PostStatusPublished:
		return blogpostv1.PostStatus_POST_STATUS_PUBLISHED, nil
	case PostStatusArchived:
		return blogpostv1.PostStatus_POST_STATUS_ARCHIVED, nil
	default:
		return blogpostv1.PostStatus_POST_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored post status %q", status)
	}
}
