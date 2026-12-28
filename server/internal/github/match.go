package github

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keys returns the issue numbers for projectKey mentioned in text. Matching is
// case-insensitive and only accepts whole KEY-<number> tokens, bounded by
// characters that are not letters or digits.
func Keys(projectKey, text string) []int64 {
	return keyMatcher(projectKey)(text)
}

// keyMatcher prepares Keys for many texts in the same project.
func keyMatcher(projectKey string) func(text string) []int64 {
	projectKey = strings.TrimSpace(projectKey)
	if projectKey == "" {
		return func(string) []int64 { return nil }
	}
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(projectKey) + `-([0-9]+)`)
	return func(text string) []int64 { return findKeys(re, text) }
}

func findKeys(re *regexp.Regexp, text string) []int64 {
	matches := re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := map[int64]bool{}
	out := []int64{}
	for _, m := range matches {
		start, end := m[0], m[1]
		if start > 0 {
			r, _ := utf8.DecodeLastRuneInString(text[:start])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		if end < len(text) {
			r, _ := utf8.DecodeRuneInString(text[end:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
		}
		n, err := strconv.ParseInt(text[m[2]:m[3]], 10, 64)
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
		if len(out) == 10 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
