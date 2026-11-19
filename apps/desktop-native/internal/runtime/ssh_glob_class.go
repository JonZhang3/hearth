package runtime

import (
	goruntime "runtime"
	"strings"
	"unicode"
)

type sshGlobClass struct {
	ranges                 [][2]rune
	properties             []string
	negativeProperties     []string
	negate, unicode, never bool
}

var sshPosixClasses = map[string]bool{"alnum": true, "alpha": true, "ascii": false, "blank": true, "cntrl": true, "digit": true, "graph": true, "lower": true, "print": true, "punct": true, "space": true, "upper": true, "word": true, "xdigit": false}

func parseSSHGlobClass(pattern []rune, start int) (sshGlobAtom, int, bool) {
	class := &sshGlobClass{}
	i := start + 1
	saw := false
	var rangeStart rune
	hasRange := false
	for i < len(pattern) {
		ch := pattern[i]
		if i == start+1 && (ch == '!' || ch == '^') {
			class.negate = true
			i++
			continue
		}
		if ch == ']' && saw {
			if len(class.ranges) == 0 && len(class.properties) == 0 && len(class.negativeProperties) == 0 {
				class.never = true
				return sshGlobAtom{kind: 'c', class: class}, len(pattern), true
			}
			if !class.negate && len(class.ranges) == 1 && class.ranges[0][0] == class.ranges[0][1] && len(class.properties) == 0 && len(class.negativeProperties) == 0 {
				return sshGlobAtom{kind: 'l', literal: class.ranges[0][0]}, i + 1, true
			}
			return sshGlobAtom{kind: 'c', class: class}, i + 1, true
		}
		saw = true
		if ch == '[' {
			found := false
			for name, uflag := range sshPosixClasses {
				token := []rune("[:" + name + ":]")
				if len(pattern)-i < len(token) || string(pattern[i:i+len(token)]) != string(token) {
					continue
				}
				if hasRange {
					return sshGlobAtom{kind: 'c', class: &sshGlobClass{never: true}}, len(pattern), true
				}
				class.unicode = class.unicode || uflag
				if name == "graph" {
					class.negativeProperties = append(class.negativeProperties, name)
				} else {
					class.properties = append(class.properties, name)
				}
				i += len(token)
				found = true
				break
			}
			if found {
				continue
			}
		}
		if hasRange {
			if ch >= rangeStart {
				class.ranges = append(class.ranges, [2]rune{rangeStart, ch})
			}
			hasRange = false
			i++
			continue
		}
		if i+2 < len(pattern) && pattern[i+1] == '-' && pattern[i+2] == ']' {
			class.ranges = append(class.ranges, [2]rune{ch, ch}, [2]rune{'-', '-'})
			i += 2
			continue
		}
		if i+1 < len(pattern) && pattern[i+1] == '-' {
			rangeStart = ch
			hasRange = true
			i += 2
			continue
		}
		class.ranges = append(class.ranges, [2]rune{ch, ch})
		i++
	}
	return sshGlobAtom{}, start, false
}
func sshClassProperty(name string, ch rune) bool {
	letter := unicode.IsLetter(ch) || unicode.Is(unicode.Nl, ch)
	digit := unicode.Is(unicode.Nd, ch)
	fold := goruntime.GOOS == "darwin" || goruntime.GOOS == "windows"
	switch name {
	case "alnum":
		return letter || digit
	case "alpha":
		return letter
	case "ascii":
		return ch <= 127
	case "blank":
		return unicode.Is(unicode.Zs, ch) || ch == '\t'
	case "cntrl":
		return unicode.Is(unicode.Cc, ch)
	case "digit":
		return digit
	case "graph":
		return unicode.Is(unicode.Z, ch) || unicode.Is(unicode.C, ch)
	case "lower":
		return unicode.Is(unicode.Ll, ch) || (fold && unicode.Is(unicode.Lu, ch))
	case "upper":
		return unicode.Is(unicode.Lu, ch) || (fold && unicode.Is(unicode.Ll, ch))
	case "print":
		return unicode.Is(unicode.C, ch)
	case "punct":
		return unicode.Is(unicode.P, ch)
	case "space":
		return unicode.Is(unicode.Z, ch) || strings.ContainsRune("\t\r\n\v\f", ch)
	case "word":
		return letter || digit || unicode.Is(unicode.Pc, ch)
	case "xdigit":
		return ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' || ch >= 'A' && ch <= 'F'
	}
	return false
}
func (class *sshGlobClass) matches(ch rune) bool {
	if class.never {
		return false
	}
	positive := false
	for _, interval := range class.ranges {
		positive = positive || ch >= interval[0] && ch <= interval[1]
	}
	for _, property := range class.properties {
		positive = positive || sshClassProperty(property, ch)
	}
	negative := false
	for _, property := range class.negativeProperties {
		negative = negative || sshClassProperty(property, ch)
	}
	result := false
	if len(class.ranges)+len(class.properties) > 0 {
		result = positive != class.negate
	}
	if len(class.negativeProperties) > 0 {
		result = result || (negative == class.negate)
	}
	return result
}

func (class *sshGlobClass) allowsDot() bool {
	return len(class.ranges)+len(class.properties) > 0 && len(class.negativeProperties) > 0
}
func sshGlobCanonical(ch rune, unicodeMode bool) rune {
	if unicodeMode {
		small := ch
		for next := unicode.SimpleFold(ch); next != ch; next = unicode.SimpleFold(next) {
			if next < small {
				small = next
			}
		}
		return small
	}
	upper := unicode.ToUpper(ch)
	if ch >= 128 && upper < 128 {
		return ch
	}
	return upper
}
func sshGlobRuneEqual(a, b rune, ignoreCase, unicodeMode bool) bool {
	if !ignoreCase {
		return a == b
	}
	return sshGlobCanonical(a, unicodeMode) == sshGlobCanonical(b, unicodeMode)
}
func (class *sshGlobClass) matchesFolded(ch rune, ignoreCase, unicodeMode bool) bool {
	if !ignoreCase {
		return class.matches(ch)
	}
	// Canonicalize alternatives before applying negation, rather than OR-ing
	// already-negated results, which would wrongly admit excluded letters.
	copy := *class
	copy.ranges = nil
	for _, interval := range class.ranges {
		matched := false
		for candidate := ch; ; {
			if candidate >= interval[0] && candidate <= interval[1] && sshGlobRuneEqual(ch, candidate, true, unicodeMode) {
				matched = true
			}
			candidate = unicode.SimpleFold(candidate)
			if candidate == ch {
				break
			}
		}
		if matched {
			copy.ranges = append(copy.ranges, [2]rune{ch, ch})
		} else {
			copy.ranges = append(copy.ranges, [2]rune{1, 0})
		}
	}
	return copy.matches(ch)
}
