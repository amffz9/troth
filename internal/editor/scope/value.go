package scope

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// readString reads one quoted string at the start of s and returns its value
// and the text after it. A non-empty reason means s does not hold a valid one.
func readString(s string) (value, rest, reason string) {
	if s == "" {
		return "", "", "a value is missing"
	}
	quote := s[0]
	if quote == '\'' {
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return "", "", "unterminated string"
		}
		value = s[1 : 1+end]
		if hasControl(value) {
			return "", "", "a string has a control character"
		}
		return value, s[end+2:], ""
	}
	if quote != '"' {
		return "", "", "a value must be a quoted string or a list of quoted strings"
	}
	var b strings.Builder
	for i := 1; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			return b.String(), s[i+1:], ""
		case c == '\\':
			r, n, why := readEscape(s[i+1:])
			if why != "" {
				return "", "", why
			}
			b.WriteRune(r)
			i += 1 + n
		case c < 0x20 && c != '\t', c == 0x7f:
			return "", "", "a string has a control character"
		default:
			b.WriteByte(c)
			i++
		}
	}
	return "", "", "unterminated string"
}

// readEscape decodes the escape after a backslash and says how many bytes it
// used.
func readEscape(s string) (r rune, n int, reason string) {
	if s == "" {
		return 0, 0, "unterminated string"
	}
	switch s[0] {
	case 'b':
		return '\b', 1, ""
	case 't':
		return '\t', 1, ""
	case 'n':
		return '\n', 1, ""
	case 'f':
		return '\f', 1, ""
	case 'r':
		return '\r', 1, ""
	case '"':
		return '"', 1, ""
	case '\\':
		return '\\', 1, ""
	case 'u', 'U':
		digits := 4
		if s[0] == 'U' {
			digits = 8
		}
		if len(s) < 1+digits {
			return 0, 0, "a unicode escape is too short"
		}
		code, err := strconv.ParseUint(s[1:1+digits], 16, 32)
		if err != nil || !utf8.ValidRune(rune(code)) {
			return 0, 0, "a unicode escape is not a valid character"
		}
		return rune(code), 1 + digits, ""
	}
	return 0, 0, "unknown escape in a string"
}

// readStrings reads a one-line array of strings at the start of s.
func readStrings(s string) (values []string, rest, reason string) {
	s = s[1:] // the opening bracket
	values = []string{}
	for {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			return nil, "", "an array must be closed with ] on the same line"
		}
		if s[0] == ']' {
			return values, s[1:], ""
		}
		var v string
		v, s, reason = readString(s)
		if reason != "" {
			return nil, "", reason
		}
		values = append(values, v)
		s = strings.TrimLeft(s, " \t")
		switch {
		case s == "":
			return nil, "", "an array must be closed with ] on the same line"
		case s[0] == ',':
			s = s[1:]
		case s[0] != ']':
			return nil, "", "expected a comma or ] in the array"
		}
	}
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] < 0x20 && s[i] != '\t') || s[i] == 0x7f {
			return true
		}
	}
	return false
}
