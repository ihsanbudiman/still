package docs

import (
	"strings"
	"testing"
)

func TestLocateSelectionAfterEdits(t *testing.T) {
	// Mark the selection with [brackets] before and after the edit.
	long := strings.Repeat("Lorem ipsum dolor. ", 8)
	for name, c := range map[string]struct{ before, after string }{
		"text added above":               {"one\n[cat] sat", "zero\none\n[cat] sat"},
		"repeated words, edit nearby":    {"asdfadsf\n\n\nadsf[asdfadsf]\n\nadsf", "asdfadsf\n\nnew\nadsf[asdfadsf]\nmore\nadsf"},
		"repeated words, both sides":     {"cat\n" + long + "my [cat] sleeps" + long, "cat\nNew. " + long + "so my [cat] sleeps well" + long},
		"typed inside the selection":     {"cat\nmy [old cat] sleeps", "cat\nmy [old grey cat] sleeps"},
		"edited, same words elsewhere":   {"asdfadsf\nadsf[asdfadsf]\nend", "asdfadsf\nadsf[asdf adsf]\nend"},
		"edited in the middle of a page": {long + "\nmy [old cat] sleeps\n" + long, long + "\nmy [old cats] sleeps\n" + long},
		"unicode":                        {"🙂[猫が好き]。\n猫が好き", "🙂[猫も好き]。\n猫が好き"},
		"equal repeats":                  {"[cat]", "cat cat"},
		"overlapping repeats":            {"[aa]", "aaa"},
		"near tie":                       {"a [cat] b\nx cat y", "z cat z\nq cat q"},
		"replaced":                       {"my [cat] sleeps", "my dog sleeps"},
		"removed":                        {"my [cat] sleeps", "my sleeps"},
	} {
		parse := func(s string) (prefix, quote, suffix string) {
			prefix, rest, ok := strings.Cut(s, "[")
			if !ok {
				return "", "", ""
			}
			quote, suffix, _ = strings.Cut(rest, "]")
			return
		}
		prefix, quote, suffix := parse(c.before)
		if r := []rune(prefix); len(r) > anchorContext {
			prefix = string(r[len(r)-anchorContext:])
		}
		if r := []rune(suffix); len(r) > anchorContext {
			suffix = string(r[:anchorContext])
		}
		wantPrefix, wantQuote, _ := parse(c.after)
		text := strings.NewReplacer("[", "", "]", "").Replace(c.after)
		from, to, ok := locate(prefix, quote, suffix, text)
		if ok != (wantQuote != "") {
			t.Errorf("%s: placed = %v", name, ok)
		} else if ok && (from != len(wantPrefix) || text[from:to] != wantQuote) {
			t.Errorf("%s: got %q at %d", name, text[from:to], from)
		}
	}
}
