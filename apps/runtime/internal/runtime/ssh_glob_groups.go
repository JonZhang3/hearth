package runtime

import (
	goruntime "runtime"
	"strings"
	"unicode/utf16"
)

type sshGlobAtom struct {
	kind           rune
	literal        rune
	class          *sshGlobClass
	alternatives   [][]sshGlobAtom
	exclusions     [][]sshGlobAtom
	starChunk      bool
	minOne         bool
	emptyExt       bool
	doubleNegative bool
}

func parseSSHGlobAtoms(pattern []rune) []sshGlobAtom {
	result := []sshGlobAtom{}
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		if strings.ContainsRune("@?+*!", ch) && i+1 < len(pattern) && pattern[i+1] == '(' {
			depth := 1
			start := i + 2
			alternatives := [][]sshGlobAtom{}
			closed := -1
			for j := start; j < len(pattern); j++ {
				if pattern[j] == '[' {
					end := j + 1
					if end < len(pattern) && (pattern[end] == '!' || pattern[end] == '^') {
						end++
					}
					if end < len(pattern) && pattern[end] == ']' {
						end++
					}
					for end < len(pattern) && pattern[end] != ']' {
						end++
					}
					if end == len(pattern) {
						break
					}
					j = end
					continue
				}
				if pattern[j] == '(' {
					depth++
				}
				if pattern[j] == ')' {
					depth--
					if depth == 0 {
						alternatives = append(alternatives, parseSSHGlobAtoms(pattern[start:j]))
						closed = j
						break
					}
				}
				if pattern[j] == '|' && depth == 1 {
					alternatives = append(alternatives, parseSSHGlobAtoms(pattern[start:j]))
					start = j + 1
				}
			}
			if closed >= 0 {
				last := alternatives[len(alternatives)-1]
				group := sshGlobAtom{kind: 'g', literal: ch, alternatives: alternatives, emptyExt: len(last) == 0 || (len(last) > 0 && last[len(last)-1].kind == 'g')}
				if ch == '!' && len(alternatives) == 1 && len(last) == 1 && last[0].kind == 'g' && last[0].literal == '!' {
					group.doubleNegative = true
					group.literal = '@'
					group.alternatives = last[0].alternatives
					group.emptyExt = false
				}
				result = append(result, group)
				i = closed
				continue
			}
		}
		if ch == '[' {
			if atom, end, ok := parseSSHGlobClass(pattern, i); ok {
				result = append(result, atom)
				i = end - 1
				continue
			}
		}

		if ch == '*' || ch == '?' {
			result = append(result, sshGlobAtom{kind: ch})
		} else {
			result = append(result, sshGlobAtom{kind: 'l', literal: ch})
		}
	}
	// Preserve raw-string chunk boundaries for minimatch's nonempty-star rule
	// inside an entire negated alternative. Appended suffix chunks remain separate.
	for start := 0; start < len(result); {
		end := start
		onlyStars := true
		for end < len(result) && result[end].kind != 'g' {
			onlyStars = onlyStars && result[end].kind == '*'
			end++
		}
		if onlyStars {
			for i := start; i < end; i++ {
				result[i].starChunk = true
			}
		}
		if end == start {
			start++
		} else {
			start = end
		}
	}
	return result
}

func prepareSSHGlobNegations(atoms, outer []sshGlobAtom, exclusion, startAllowed bool) []sshGlobAtom {
	result := append([]sshGlobAtom(nil), atoms...)
	simple := true
	for _, atom := range result {
		if atom.kind == 'g' {
			simple = false
		}
	}
	for i := range result {
		if exclusion && simple && startAllowed && result[i].starChunk {
			result[i].minOne = true
		}
		if result[i].kind != 'g' {
			continue
		}
		currentStart := startAllowed
		for _, prior := range atoms[:i] {
			if prior.kind != 'g' || prior.literal != '!' {
				currentStart = false
			}
		}
		tail := append(append([]sshGlobAtom(nil), atoms[i+1:]...), outer...)
		if result[i].literal == '!' {
			flattened := [][]sshGlobAtom{}
			for _, alternative := range result[i].alternatives {
				if len(alternative) == 1 && alternative[0].kind == 'g' && alternative[0].literal == '@' {
					flattened = append(flattened, alternative[0].alternatives...)
				} else {
					flattened = append(flattened, alternative)
				}
			}
			result[i].alternatives = flattened
		}
		alternatives := make([][]sshGlobAtom, len(result[i].alternatives))
		for j, alternative := range result[i].alternatives {
			if result[i].doubleNegative {
				alternative = append(append([]sshGlobAtom(nil), alternative...), tail...)
			}
			alternatives[j] = prepareSSHGlobNegations(alternative, tail, false, currentStart)
		}
		result[i].alternatives = alternatives
		if result[i].literal == '!' {
			for _, alternative := range result[i].alternatives {
				combined := append(append([]sshGlobAtom(nil), alternative...), tail...)
				result[i].exclusions = append(result[i].exclusions, prepareSSHGlobNegations(combined, nil, true, currentStart))
			}
		}
	}
	return result
}

// matchSSHGlobGroups evaluates nested extglobs as sets of reachable
// positions. Empty alternatives cannot spin in repeated groups; no shell or
// JavaScript engine participates in matching.
func matchSSHGlobGroups(pattern, name string) bool {
	return matchGlobGroups(pattern, name, goruntime.GOOS == "darwin" || goruntime.GOOS == "windows")
}

func matchGlobGroups(pattern, name string, ignoreCase bool) bool {
	units := func(value string) []rune {
		encoded := utf16.Encode([]rune(value))
		result := make([]rune, len(encoded))
		for i, unit := range encoded {
			result[i] = rune(unit)
		}
		return result
	}
	atoms := parseSSHGlobAtoms(units(pattern))
	var usesUnicode func([]sshGlobAtom) bool
	usesUnicode = func(atoms []sshGlobAtom) bool {
		for _, atom := range atoms {
			if atom.kind == 'c' && atom.class.unicode {
				return true
			}
			for _, alt := range atom.alternatives {
				if usesUnicode(alt) {
					return true
				}
			}
		}
		return false
	}
	unicodeMode := usesUnicode(atoms)
	input := units(name)
	if unicodeMode {
		atoms = parseSSHGlobAtoms([]rune(pattern))
		input = []rune(name)
	}
	var sequence func([]sshGlobAtom, int) map[int]bool
	var atom func(sshGlobAtom, int) map[int]bool
	sequence = func(atoms []sshGlobAtom, start int) map[int]bool {
		positions := map[int]bool{start: true}
		for _, current := range atoms {
			next := map[int]bool{}
			for position := range positions {
				for end := range atom(current, position) {
					next[end] = true
				}
			}
			positions = next
			if len(positions) == 0 {
				break
			}
		}
		return positions
	}
	atom = func(current sshGlobAtom, start int) map[int]bool {
		result := map[int]bool{}
		switch current.kind {
		case 'l':
			if start < len(input) && sshGlobRuneEqual(input[start], current.literal, ignoreCase, unicodeMode) {
				result[start+1] = true
			}
		case '?', 'c':
			if start < len(input) && (start != 0 || input[start] != '.' || current.kind == 'c' && current.class.allowsDot()) {
				if current.kind == '?' {
					result[start+1] = true
				} else if current.class.matchesFolded(input[start], ignoreCase, unicodeMode) {
					result[start+1] = true
				}
			}
		case '*':
			if start == 0 && len(input) > 0 && input[0] == '.' {
				return result
			}
			first := start
			if current.minOne {
				first++
			}
			for end := first; end <= len(input); end++ {
				result[end] = true
			}
		case 'g':
			if current.literal == '!' {
				if start == 0 && len(input) > 0 && input[0] == '.' {
					return result
				}
				empty := current.emptyExt
				if !empty {
					for _, excluded := range current.exclusions {
						if sequence(excluded, start)[len(input)] {
							return result
						}
					}
				}
				first := start
				if empty {
					first++
				}
				for end := first; end <= len(input); end++ {
					result[end] = true
				}
				return result
			}
			if current.literal == '?' || current.literal == '*' {
				result[start] = true
			}
			queue := []int{start}
			expanded := map[int]bool{}
			for len(queue) > 0 {
				position := queue[0]
				queue = queue[1:]
				if expanded[position] {
					continue
				}
				expanded[position] = true
				for _, alternative := range current.alternatives {
					for end := range sequence(alternative, position) {
						result[end] = true
						if (current.literal == '*' || current.literal == '+') && !expanded[end] {
							queue = append(queue, end)
						}
					}
				}
				if current.literal == '@' || current.literal == '?' {
					break
				}
			}
		}
		return result
	}
	return sequence(prepareSSHGlobNegations(atoms, nil, false, true), 0)[len(input)]
}
