// Package objectfilter matches source-relative paths before key mapping.
// Matching never normalizes case, Unicode, repeated slashes or dot segments.
package objectfilter

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	Include         = "INCLUDE"
	Exclude         = "EXCLUDE"
	Glob            = "GLOB"
	Regex           = "REGEX"
	Prefix          = "PREFIX"
	MaxRules        = 100
	MaxPatternBytes = 1024
)

type Rule struct {
	Action  string `json:"action"`
	Type    string `json:"type"`
	Pattern string `json:"pattern"`
}

type test func(string) bool

// Matcher is immutable and may be shared by concurrent workers.
type Matcher struct {
	includes []test
	excludes []test
}

// Compile checks the exact rule representation also stored with the scan.
// An empty list matches everything and requires no extra allocations.
func Compile(rules []Rule) (*Matcher, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	if len(rules) > MaxRules {
		return nil, fmt.Errorf("at most %d object filters are allowed", MaxRules)
	}
	var m Matcher
	for i, r := range rules {
		if len(r.Pattern) == 0 || len(r.Pattern) > MaxPatternBytes || !utf8.ValidString(r.Pattern) || strings.ContainsRune(r.Pattern, 0) {
			return nil, fmt.Errorf("filter %d: expected 1–%d UTF-8 bytes without NUL", i+1, MaxPatternBytes)
		}
		var match test
		switch r.Type {
		case Prefix:
			match = func(s string) bool { return strings.HasPrefix(s, r.Pattern) }
		case Glob, Regex:
			pattern := r.Pattern
			if r.Type == Glob {
				var err error
				pattern, err = glob(pattern)
				if err != nil {
					return nil, fmt.Errorf("filter %d: %w", i+1, err)
				}
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("filter %d: %w", i+1, err)
			}
			match = re.MatchString
		default:
			return nil, fmt.Errorf("filter %d: type must be PREFIX, GLOB or REGEX", i+1)
		}
		switch r.Action {
		case Include:
			m.includes = append(m.includes, match)
		case Exclude:
			m.excludes = append(m.excludes, match)
		default:
			return nil, fmt.Errorf("filter %d: action must be INCLUDE or EXCLUDE", i+1)
		}
	}
	return &m, nil
}

// Match strips exactly the task's source prefix. Exclusions override any
// inclusion, independent of row order. With no includes the default is allow.
func (m *Matcher) Match(key, prefix string) bool {
	if m == nil {
		return true
	}
	path, ok := strings.CutPrefix(key, prefix)
	if !ok {
		return false
	}
	for _, exclude := range m.excludes {
		if exclude(path) {
			return false
		}
	}
	for _, include := range m.includes {
		if include(path) {
			return true
		}
	}
	return len(m.includes) == 0
}

// A glob matches the whole path. * and ? stay within one path segment.
// ** crosses slashes and **/ also matches zero directories. A backslash
// quotes the next character. Other punctuation is literal.
func glob(pattern string) (string, error) {
	var b strings.Builder
	b.WriteString(`(?s)\A`)
	runes := []rune(pattern)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '*':
			if i+1 == len(runes) || runes[i+1] != '*' {
				b.WriteString("[^/]*")
				continue
			}
			i++
			if (i == 1 || runes[i-2] == '/') && i+1 < len(runes) && runes[i+1] == '/' {
				b.WriteString("(?:.*/)?")
				i++
			} else {
				b.WriteString(".*")
			}
		case '?':
			b.WriteString("[^/]")
		case '\\':
			i++
			if i >= len(runes) {
				return "", fmt.Errorf("incomplete escape in glob")
			}
			b.WriteString(regexp.QuoteMeta(string(runes[i])))
		default:
			b.WriteString(regexp.QuoteMeta(string(runes[i])))
		}
	}
	b.WriteString(`\z`)
	return b.String(), nil
}
