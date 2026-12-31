package bridge

import (
	"bytes"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Distinct from errNativeConfig: never rebuild a credential file because a
// line cannot be interpreted. Errors must not include any of its contents.
var errNativeDotenv = errors.New("无法安全更新助手的 .env 文件，已保留原文件")

var (
	dotenvKey       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	dotenvBare      = regexp.MustCompile(`^[A-Za-z0-9_./:+,@=%-]+$`)
	dotenvExpansion = regexp.MustCompile(`\\\$|\$[a-zA-Z0-9_({]`)
)

type dotenvBinding struct {
	key                    string
	line, start, end, next int // raw byte offsets, with the value in [start:end]
}

// Parse literal values, never consult the process environment or evaluate
// substitutions. Quoted values may be followed only by whitespace or a comment.
func dotenvValue(src string) (string, int, error) {
	if src == "" || (src[0] != '"' && src[0] != '\'') {
		for i := 1; i < len(src); i++ {
			if src[i] == '#' && (src[i-1] == ' ' || src[i-1] == '\t') {
				src = src[:i]
				break
			}
		}
		src = strings.TrimRight(src, " \t")
		return src, len(src), nil
	}
	var value strings.Builder
	quote := src[0]
	for i := 1; i < len(src); i++ {
		ch := src[i]
		if ch == quote {
			// Some readers consume the quote after a pair of backslashes
			// as data and may swallow a following assignment.
			if src[i-1] == '\\' {
				return "", 0, errNativeDotenv
			}
			rest := strings.TrimLeft(src[i+1:], " \t")
			if rest != "" && rest[0] != '#' {
				return "", 0, errNativeDotenv
			}
			return value.String(), i + 1, nil
		}
		if ch == '\\' && i+1 < len(src) {
			next := src[i+1]
			switch {
			case next == '\\' || next == quote:
				ch = next
				i++
			case quote == '"' && (next == 'n' || next == 'r' || next == 't'):
				ch = map[byte]byte{'n': '\n', 'r': '\r', 't': '\t'}[next]
				i++
			}
		}
		value.WriteByte(ch)
	}
	return "", 0, errNativeDotenv
}

func parseNativeDotenv(raw []byte) (map[string]any, []dotenvBinding, error) {
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, nil, errNativeDotenv
	}
	doc := map[string]any{}
	var bindings []dotenvBinding
	seen := map[string]bool{}
	body := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	offset := len(raw) - len(body)
	for row := range strings.SplitAfterSeq(string(body), "\n") {
		line, lf := strings.CutSuffix(row, "\n")
		if lf {
			line = strings.TrimSuffix(line, "\r")
		}
		b := dotenvBinding{line: offset, next: offset + len(row)}
		offset = b.next
		if strings.ContainsRune(line, '\r') {
			return nil, nil, errNativeDotenv
		}
		s := strings.TrimLeft(line, " \t")
		if s == "" || s[0] == '#' {
			continue
		}
		b.line += len(line) - len(s)
		name, rhs, ok := strings.Cut(strings.TrimPrefix(s, "export "), "=")
		b.key = strings.Trim(name, " \t")
		// First and last definitions win in different readers. Case-only
		// variants may also denote the same environment key on Windows.
		if !ok || !dotenvKey.MatchString(b.key) || seen[strings.ToUpper(b.key)] {
			return nil, nil, errNativeDotenv
		}
		seen[strings.ToUpper(b.key)] = true
		payload := strings.TrimLeft(rhs, " \t")
		b.start = b.line + len(s) - len(payload)
		if len(rhs) > len(payload) && strings.HasPrefix(payload, "#") {
			// KEY= # comment: retain the original separator before the '#'.
			b.start -= len(rhs) - len(payload)
			payload = ""
		}
		value, size, err := dotenvValue(payload)
		if err != nil {
			return nil, nil, err
		}
		doc[b.key] = value
		b.end = b.start + size
		bindings = append(bindings, b)
	}
	return doc, bindings, nil
}

func dotenvSettings(data []byte) (map[string]any, error) {
	doc, _, err := parseNativeDotenv(data)
	return doc, err
}

// Restrict output to the common literal forms of godotenv, python-dotenv
// and Vibe's Rust parser. Even a single-quoted ${...} is expanded by Python.
// godotenv v1.5.1 treats a trailing backslash as escaping the closing quote.
func dotenvLiteral(value string) (string, error) {
	if !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n") || strings.Contains(value, "${") {
		return "", errNativeDotenv
	}
	if dotenvBare.MatchString(value) {
		return value, nil
	}
	if strings.HasSuffix(value, `\`) {
		return "", errNativeDotenv
	}
	if !strings.Contains(value, "'") && !strings.Contains(value, `\\`) {
		return "'" + value + "'", nil
	}
	if dotenvExpansion.MatchString(value) || strings.Contains(value, "`") || strings.HasSuffix(value, `"`) {
		return "", errNativeDotenv
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`, nil
}

func patchNativeDotenv(raw []byte, patch map[string]any) ([]byte, error) {
	doc, bindings, err := parseNativeDotenv(raw)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for key, v := range patch {
		if !dotenvKey.MatchString(key) {
			return nil, errNativeDotenv
		}
		if v != nil {
			s, ok := v.(string)
			if !ok {
				return nil, errNativeDotenv
			}
			if values[key], err = dotenvLiteral(s); err != nil {
				return nil, err
			}
		}
	}
	var out bytes.Buffer
	newline := "\n"
	if i := bytes.IndexByte(raw, '\n'); i > 0 && raw[i-1] == '\r' {
		newline = "\r\n"
	}
	last := 0
	for _, b := range bindings {
		v, edit := patch[b.key]
		if !edit {
			continue
		}
		if v == nil {
			// Keep an inline comment as a comment on its own line.
			if at := bytes.IndexByte(raw[b.end:b.next], '#'); at >= 0 {
				out.Write(raw[last:b.line])
				last = b.end + at
			} else {
				out.Write(bytes.TrimRight(raw[last:b.line], " \t"))
				last = b.next
			}
			continue
		}
		out.Write(raw[last:b.start])
		literal := values[b.key]
		if bytes.Count(raw[b.end:b.next], []byte("#")) > 1 && dotenvBare.MatchString(literal) {
			// godotenv v1.5.1 would cut a bare value at the last comment
			// marker, while Python and Vibe cut it at the first one.
			literal = "'" + literal + "'"
		}
		out.WriteString(literal)
		if b.end < len(raw) && raw[b.end] == '#' {
			out.WriteByte(' ')
		}
		last = b.end
	}
	out.Write(raw[last:])
	for _, key := range slices.Sorted(maps.Keys(values)) {
		if _, ok := doc[key]; ok {
			continue
		}
		if out.Len() != 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteString(newline)
		}
		out.WriteString(key + "=" + values[key])
		if len(raw) == 0 || raw[len(raw)-1] == '\n' {
			out.WriteString(newline)
		}
	}
	if out.Len() == 0 && len(raw) != 0 {
		out.WriteString(newline)
	}
	updated := out.Bytes()
	check, err := dotenvSettings(updated)
	if err != nil {
		return nil, err
	}
	for key, want := range patch {
		got, exists := check[key]
		if want == nil && exists || want != nil && got != want {
			return nil, errNativeDotenv
		}
	}
	return updated, nil
}
