package probe

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
)

// The controller validates a field with a java.util.regex pattern and
// matches() it against the whole value. A probe that has to write some
// valid value to a field it knows nothing else about derives one from that
// pattern: Alternatives for an enumeration, Sample for anything else.

// SplitAlternatives returns the top-level alternatives of a pattern, leaving
// alternations inside groups and character classes alone.
func SplitAlternatives(pattern string) []string {
	var out []string
	depth, inClass, start := 0, false, 0
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
			// A ']' first in a class (or after '^') is a literal.
			if i+1 < len(pattern) && pattern[i+1] == '^' {
				i++
			}
			if i+1 < len(pattern) && pattern[i+1] == ']' {
				i++
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '|' && depth == 0:
			out = append(out, pattern[start:i])
			start = i + 1
		}
	}
	return append(out, pattern[start:])
}

// Alternatives returns the values of a pattern that is a plain enumeration
// ("auto|manual", "^true|false$"), in the pattern's order, with the anchors
// on each alternative dropped and empty alternatives ("^$") left out. ok is
// false for anything that is not a list of literal words.
func Alternatives(pattern string) (values []string, ok bool) {
	for _, alt := range SplitAlternatives(pattern) {
		alt = strings.TrimSuffix(strings.TrimPrefix(alt, "^"), "$")
		if alt == "" {
			continue
		}
		if strings.ContainsAny(alt, `\[](){}*+?.^$|`) {
			return nil, false
		}
		values = append(values, alt)
	}
	return values, len(values) > 0
}

// preferences are the characters Sample tries first from a character class
// or a wildcard, per variant. 'a' before '1' keeps a sampled MAC address
// unicast (0xaa) and puts '1' in each octet of a dotted quad, which no
// octet rule refuses.
var preferences = []string{"a1", "b2", "c3"}

// Sample returns a non-empty value the pattern matches. variant picks among
// different values (0, 1, 2), where the pattern leaves room for more than
// one. The first top-level alternative Go's regexp engine can read and that
// yields a non-empty value is used, so an alternative with Java-only syntax
// (lookaround) is skipped rather than guessed at. The value is checked
// against that alternative before it is returned.
func Sample(pattern string, variant int) (string, error) {
	if variant < 0 || variant >= len(preferences) {
		return "", fmt.Errorf("variant %d is out of range", variant)
	}
	var reasons []string
	for _, alt := range SplitAlternatives(pattern) {
		re, err := syntax.Parse(alt, syntax.Perl)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("%q: %v", alt, err))
			continue
		}
		// The shortest value first; an alternative that is all optional
		// parts (".{0,128}") then takes one of each instead of nothing.
		value, err := sample(re, preferences[variant], false)
		if err == nil && value == "" {
			value, err = sample(re, preferences[variant], true)
		}
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("%q: %v", alt, err))
			continue
		}
		if value == "" {
			continue
		}
		check, err := regexp.Compile(`^(?:` + alt + `)$`)
		if err != nil || !check.MatchString(value) {
			reasons = append(reasons, fmt.Sprintf("%q: sampled %q, which it does not match", alt, value))
			continue
		}
		return value, nil
	}
	if len(reasons) == 0 {
		return "", errors.New("the pattern only matches the empty string")
	}
	return "", fmt.Errorf("no alternative can be sampled: %s", strings.Join(reasons, "; "))
}

// Matches reports whether value matches the whole pattern, and whether Go's
// engine could read the pattern at all (Java lookaround it cannot).
func Matches(pattern, value string) (match, readable bool) {
	re, err := regexp.Compile(`^(?:` + pattern + `)$`)
	if err != nil {
		return false, false
	}
	return re.MatchString(value), true
}

// sample builds a value re matches, taking each optional part zero times,
// or once when grow is set.
func sample(re *syntax.Regexp, prefer string, grow bool) (string, error) {
	switch re.Op {
	case syntax.OpNoMatch:
		return "", errors.New("matches nothing")
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText,
		syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return "", nil
	case syntax.OpStar, syntax.OpQuest:
		if !grow {
			return "", nil
		}
		return sample(re.Sub[0], prefer, grow)
	case syntax.OpLiteral:
		return string(re.Rune), nil
	case syntax.OpCharClass:
		return string(pickRune(re.Rune, prefer)), nil
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return prefer[:1], nil
	case syntax.OpCapture, syntax.OpPlus:
		return sample(re.Sub[0], prefer, grow)
	case syntax.OpRepeat:
		one, err := sample(re.Sub[0], prefer, grow)
		n := re.Min
		if n == 0 && grow && re.Max != 0 {
			n = 1
		}
		return strings.Repeat(one, n), err
	case syntax.OpConcat:
		var b strings.Builder
		for _, sub := range re.Sub {
			s, err := sample(sub, prefer, grow)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
		}
		return b.String(), nil
	case syntax.OpAlternate:
		// The first alternative with a value: "^$|..." allows empty, and
		// empty is a clear, not a value.
		for _, sub := range re.Sub {
			if s, err := sample(sub, prefer, grow); err == nil && s != "" {
				return s, nil
			}
		}
		return "", nil
	}
	return "", fmt.Errorf("unsupported %v", re.Op)
}

// pickRune chooses from a class's [lo, hi] pairs: a preferred character it
// holds, else its first printable ASCII one, else its first.
func pickRune(ranges []rune, prefer string) rune {
	holds := func(r rune) bool {
		for i := 0; i+1 < len(ranges); i += 2 {
			if ranges[i] <= r && r <= ranges[i+1] {
				return true
			}
		}
		return false
	}
	for _, r := range prefer {
		if holds(r) {
			return r
		}
	}
	for r := rune('!'); r <= '~'; r++ {
		if holds(r) && unicode.IsPrint(r) {
			return r
		}
	}
	return ranges[0]
}

// invalidStrings are the strings InvalidString offers, in order: none is a
// word an enumeration lists, and punctuation and a space break most
// constrained patterns.
var invalidStrings = []string{"!!invalid!!", "not a valid value!"}

// InvalidString returns a string the pattern refuses, for a probe that
// checks whether the controller validates a field. It returns "" with the
// reason when there is none: the pattern is empty or accepts every string
// offered, or Go's engine cannot read it (Java lookaround).
func InvalidString(pattern string) (string, string) {
	if pattern == "" {
		return "", "the field has no pattern, so every string is valid"
	}
	for _, v := range invalidStrings {
		match, readable := Matches(pattern, v)
		if !readable {
			return "", "Go's engine cannot read the pattern"
		}
		if !match {
			return v, ""
		}
	}
	return "", "the pattern accepts every invalid string offered"
}

// invalidIntegerCeiling is how far InvalidInteger looks for an upper bound.
const invalidIntegerCeiling = 1_000_000_000_000

// InvalidInteger returns an integer the pattern refuses: -1 when the
// pattern refuses negatives, else one past the largest value the pattern
// accepts below invalidIntegerCeiling, found from valid, a value it
// accepts. It returns the reason instead when the pattern bounds neither
// side or Go's engine cannot read it.
func InvalidInteger(pattern string, valid int64) (int64, string) {
	if pattern == "" {
		return 0, "the field has no pattern, so every integer is valid"
	}
	match, readable := Matches(pattern, "-1")
	if !readable {
		return 0, "Go's engine cannot read the pattern"
	}
	if !match {
		return -1, ""
	}
	matches := func(n int64) bool {
		m, _ := Matches(pattern, fmt.Sprint(n))
		return m
	}
	if !matches(valid) {
		return 0, fmt.Sprintf("the pattern refuses %d, the value it should accept", valid)
	}
	if matches(invalidIntegerCeiling) {
		return 0, "the pattern bounds neither side"
	}
	// lo is accepted and hi refused, so some n in between is accepted with
	// n+1 refused, whether or not the pattern's range is contiguous.
	lo, hi := valid, int64(invalidIntegerCeiling)
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if matches(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return hi, ""
}
