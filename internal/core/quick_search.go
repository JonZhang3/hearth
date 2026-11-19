package core

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"
)

// RankQuickSearch orders matches by name, then context, while retaining a
// bounded result set. Every query token must match one of the two fields.
func RankQuickSearch[T any](items []T, query string, limit int, fields func(T) (string, string)) []T {
	if limit <= 0 {
		return nil
	}
	tokens := QuickSearchTokens(query)
	type ranked struct {
		item                 T
		score, length, index int
	}
	compare := func(a, b ranked) int {
		if result := cmp.Compare(b.score, a.score); result != 0 {
			return result
		}
		if result := cmp.Compare(a.length, b.length); result != 0 {
			return result
		}
		return cmp.Compare(a.index, b.index)
	}
	ranking := make([]ranked, 0, min(limit, len(items)))
	for index, item := range items {
		primary, secondary := fields(item)
		name, context := strings.ToLower(primary), strings.ToLower(secondary)
		score := ScoreQuickSearchCandidate(tokens, name, context)
		if score < 0 {
			continue
		}
		length := UTF16Length(primary)
		entry := ranked{item, score, length, index}
		pos, _ := slices.BinarySearchFunc(ranking, entry, compare)
		if pos < limit {
			ranking = slices.Insert(ranking, pos, entry)
			ranking = ranking[:min(limit, len(ranking))]
		}
	}
	result := make([]T, 0, len(ranking))
	for _, entry := range ranking {
		result = append(result, entry.item)
	}
	return result
}

// QuickSearchTokens normalizes the query with the same whitespace set as JavaScript.
func QuickSearchTokens(query string) []string {
	return strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return r >= '\t' && r <= '\r' || r == ' ' || r == '\u00a0' || r == '\u1680' ||
			r >= '\u2000' && r <= '\u200a' || r == '\u2028' || r == '\u2029' ||
			r == '\u202f' || r == '\u205f' || r == '\u3000' || r == '\ufeff'
	})
}

// ScoreQuickSearchCandidate scores normalized fields and returns -1 for a non-match.
func ScoreQuickSearchCandidate(tokens []string, name, context string) int {
	score := 0
	for _, token := range tokens {
		match := max(quickSearchScore(name, token, 100), quickSearchScore(context, token, 0))
		if match < 0 {
			return -1
		}
		score += match
	}
	return score
}

// UTF16Length measures the length used by the desktop search ranking.
func UTF16Length(value string) int {
	length := 0
	for _, r := range value {
		length++
		if r >= 0x10000 {
			length++
		}
	}
	return length
}

func quickSearchScore(value, token string, weight int) int {
	if value == "" {
		return -1
	}
	if value == token {
		return 1000 + weight
	}
	if strings.HasPrefix(value, token) {
		return 800 + weight
	}
	if first := strings.Index(value, token); first >= 0 {
		for at := first; at < len(value); {
			if strings.ContainsRune("/\\-_", rune(value[at-1])) {
				return 650 + weight
			}
			next := strings.Index(value[at+1:], token)
			if next < 0 {
				break
			}
			at += next + 1
		}
		return 450 + weight - min(UTF16Length(value[:first]), 100)
	}
	for _, wanted := range token {
		at := strings.IndexRune(value, wanted)
		if at < 0 {
			return -1
		}
		value = value[at+utf8.RuneLen(wanted):]
	}
	return 200 + weight
}
