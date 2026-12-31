package util

import (
	"regexp"
	"strings"
)

var urlRegex = regexp.MustCompile(`https?://[^\s<>"„“”«»]+`)

// ExtractURLs extracts URLs from a text.
func ExtractURLs(text string) []TextMatch {
	var urls []TextMatch
	for _, match := range urlRegex.FindAllStringIndex(text, -1) {
		url := cleanURL(text[match[0]:match[1]])
		urls = append(urls, TextMatch{Text: url, Start: match[0], End: match[0] + len(url)})
	}

	return urls
}

// cleanURL removes trailing punctuation and unbalanced closing brackets from a URL.
func cleanURL(url string) string {
	// Iteratively strip trailing characters that are likely not part of the URL.
	for len(url) > 0 {
		last := url[len(url)-1]

		// Remove trailing punctuation that is almost never part of a URL at the end.
		if last == '.' || last == ',' || last == '!' || last == '?' || last == ';' || last == ':' {
			url = url[:len(url)-1]
			continue
		}

		// Remove trailing closing brackets only if they are unbalanced within the URL path
		// (i.e. there is no matching opening bracket). This preserves URLs like
		// https://en.wikipedia.org/wiki/Foo_(bar) while still trimming the outer bracket
		// in text like (https://example.com).
		if last == ')' {
			path := url[strings.Index(url, "://")+3:]
			if strings.Count(path, "(") < strings.Count(path, ")") {
				url = url[:len(url)-1]
				continue
			}
		}
		if last == ']' {
			path := url[strings.Index(url, "://")+3:]
			if strings.Count(path, "[") < strings.Count(path, "]") {
				url = url[:len(url)-1]
				continue
			}
		}

		break
	}

	return url
}
