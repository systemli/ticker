package util

import (
	"regexp"
	"strings"
	"unicode"
)

var hashtagRegex = regexp.MustCompile(`(?:^|\s)(#\S+)`)

// ExtractHashtags extracts hashtags, including the leading #, from a text.
func ExtractHashtags(text string) []TextMatch {
	var hashtags []TextMatch

	for _, match := range hashtagRegex.FindAllStringSubmatchIndex(text, -1) {
		hashtag := strings.TrimRightFunc(text[match[2]:match[3]], unicode.IsPunct)
		if len(hashtag) > 1 {
			hashtags = append(hashtags, TextMatch{Text: hashtag, Start: match[2], End: match[2] + len(hashtag)})
		}
	}

	return hashtags
}
