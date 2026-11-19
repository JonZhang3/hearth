package ui

import (
	"math"
	"strings"
	"unicode"
)

// Adapted from cmdk's command-score, retaining the original scoring penalties.
// MIT License, Copyright (c) 2022 Paco Coursey.
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
func commandScore(value, query string, keywords []string) float64 {
	if len(keywords) > 0 {
		value += " " + strings.Join(keywords, " ")
	}
	original, search := []rune(value), []rune(query)
	lower, needle := commandNormalize(value), commandNormalize(query)
	memo := map[[2]int]float64{}
	boundary := func(r rune) bool { return strings.ContainsRune("\\/_+.#\"@[({&", r) }
	space := func(r rune) bool { return unicode.IsSpace(r) || r == '-' }
	var score func(int, int) float64
	score = func(start, offset int) float64 {
		if offset >= len(needle) {
			if start == len(lower) {
				return 1
			}
			return .99
		}
		key := [2]int{start, offset}
		if result, ok := memo[key]; ok {
			return result
		}
		best := float64(0)
		for at := start; at < len(lower); at++ {
			if lower[at] != needle[offset] {
				continue
			}
			current := score(at+1, offset+1)
			if current > best {
				switch {
				case at == start:
				case at > 0 && boundary(original[at-1]):
					current *= .8
					if start > 0 {
						for _, r := range original[start : at-1] {
							if boundary(r) {
								current *= .999
							}
						}
					}
				case at > 0 && space(original[at-1]):
					current *= .9
					if start > 0 {
						for _, r := range original[start : at-1] {
							if space(r) {
								current *= .999
							}
						}
					}
				default:
					current *= .17
					if start > 0 {
						current *= math.Pow(.999, float64(at-start))
					}
				}
				if original[at] != search[offset] {
					current *= .9999
				}
			}
			if offset+1 < len(needle) && at > 0 && (current < .1 && lower[at-1] == needle[offset+1] || needle[offset+1] == needle[offset] && lower[at-1] != needle[offset]) {
				current = max(current, score(at+1, offset+2)*.1)
			}
			best = max(best, current)
		}
		memo[key] = best
		return best
	}
	return score(0, 0)
}
