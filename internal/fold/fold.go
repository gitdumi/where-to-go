// Package fold normalizes text for matching: it lowercases and replaces
// Romanian letters with their plain Latin forms, so "Muzică", "muzica" and
// "MUZICĂ" all compare equal.
package fold

import "strings"

// romanian maps each Romanian letter to its plain form. Both the comma-below
// letters (ș, ț), which are correct, and the cedilla ones (ş, ţ), which many
// sites still use, are listed. Capitals are covered by lowercasing first.
var romanian = map[rune]rune{
	'ă': 'a',
	'â': 'a',
	'î': 'i',
	'ș': 's',
	'ş': 's',
	'ț': 't',
	'ţ': 't',
}

// String returns s lowercased, with Romanian letters replaced by plain ones.
func String(s string) string {
	return strings.Map(func(r rune) rune {
		if plain, ok := romanian[r]; ok {
			return plain
		}
		return r
	}, strings.ToLower(s))
}

// Contains reports whether needle occurs in haystack, ignoring case and
// Romanian diacritics.
func Contains(haystack, needle string) bool {
	return strings.Contains(String(haystack), String(needle))
}
