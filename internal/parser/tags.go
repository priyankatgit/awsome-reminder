package parser

import (
	"regexp"
	"strings"
)

// tagRe matches a whole token that is a hashtag. Tokens such as "#123" or
// "C#" are not tags.
var tagRe = regexp.MustCompile(`^#([A-Za-z][A-Za-z0-9_-]*)$`)

// extractTags removes unquoted #tag tokens, returning the remaining tokens and
// the tags lowercased, deduped, in first-seen order (never nil).
func extractTags(toks []token) ([]token, []string) {
	tags := []string{}
	seen := map[string]bool{}
	rest := make([]token, 0, len(toks))
	for _, t := range toks {
		if !t.Quoted {
			if m := tagRe.FindStringSubmatch(t.Text); m != nil {
				tag := strings.ToLower(m[1])
				if !seen[tag] {
					seen[tag] = true
					tags = append(tags, tag)
				}
				continue
			}
		}
		rest = append(rest, t)
	}
	return rest, tags
}

// SplitTags separates #tags from the rest of input, without parsing dates or
// priority: a note title is plain text. The input is split on whitespace
// only, so quotes stay in the text (the task tokenizer would strip them).
// The text has its whitespace collapsed; tags are as extractTags returns
// them.
func SplitTags(input string) (text string, tags []string) {
	fields := strings.Fields(input)
	ftoks := make([]token, len(fields))
	for i, f := range fields {
		ftoks[i] = token{Text: f}
	}
	toks, tags := extractTags(ftoks)
	words := make([]string, 0, len(toks))
	for _, t := range toks {
		if t.Text != "" {
			words = append(words, t.Text)
		}
	}
	return strings.Join(words, " "), tags
}
