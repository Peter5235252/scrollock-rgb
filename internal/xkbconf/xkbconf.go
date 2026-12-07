// Package xkbconf holds pure, testable XKB option and desktop-config
// parsing/editing.
//
// Every editor takes the old text and returns (new_text, changed). They are
// deliberately line-oriented: desktop configs are user files, not a format we
// want to rewrite wholesale.
package xkbconf

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/peter5235252/scrollock-rgb/internal/util"
)

const (
	XkbOption     = "scrolllock:mod3"
	XprofileBegin = "# >>> scrollock-rgb >>>"
	XprofileEnd   = "# <<< scrollock-rgb <<<"
)

/* ---------------- string helpers ---------------- */

// splitLinesCRLF splits on '\n', strips one '\r' only when it directly
// precedes the '\n' (so a final unterminated line keeps a trailing '\r'), and
// does not yield a final empty line.
func splitLinesCRLF(s string) []string {
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		line := s[:i]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		out = append(out, line)
		s = s[i+1:]
	}
	return out
}

func trim(s string) string { return strings.TrimFunc(s, unicode.IsSpace) }

func trimStart(s string) string { return strings.TrimLeftFunc(s, unicode.IsSpace) }

// asciiEqFold compares case-insensitively for ASCII letters only (no Unicode
// folding).
func asciiEqFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// getFrom returns s[from:]; ok is false when from is out of range or not on a
// UTF-8 rune boundary.
func getFrom(s string, from int) (string, bool) {
	if from > len(s) || from < 0 {
		return "", false
	}
	if from < len(s) && !utf8.RuneStart(s[from]) {
		return "", false
	}
	return s[from:], true
}

func joinLinesNL(lines []string) string { return strings.Join(lines, "\n") + "\n" }

func insertLine(lines []string, idx int, v string) []string {
	lines = append(lines, "")
	copy(lines[idx+1:], lines[idx:])
	lines[idx] = v
	return lines
}

func lastIsNonEmpty(lines []string) bool {
	return len(lines) > 0 && lines[len(lines)-1] != ""
}

/* ---------------- generic helpers ---------------- */

// IsActiveLine reports whether the line is neither blank nor a comment.
func IsActiveLine(line string) bool {
	t := trimStart(line)
	return t != "" &&
		!strings.HasPrefix(t, "#") &&
		!strings.HasPrefix(t, "//") &&
		!strings.HasPrefix(t, ";") &&
		!strings.HasPrefix(t, "--")
}

func leadingWS(line string) string {
	return line[:len(line)-len(trimStart(line))]
}

// splitComment splits at the first comment marker, returning
// (code, comment_with_marker).
func splitComment(line string, markers []string) (string, string) {
	best := -1
	for _, m := range markers {
		if pos := strings.Index(line, m); pos >= 0 {
			if best < 0 || pos < best {
				best = pos
			}
		}
	}
	if best >= 0 {
		return line[:best], line[best:]
	}
	return line, ""
}

func isTokenByte(b byte) bool {
	return b == '_' || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

func findToken(haystack, token string) (int, bool) {
	start := 0
	for {
		pos := strings.Index(haystack[start:], token)
		if pos < 0 {
			return 0, false
		}
		i := start + pos
		beforeOK := i == 0 || !isTokenByte(haystack[i-1])
		after := i + len(token)
		afterOK := after >= len(haystack) || !isTokenByte(haystack[after])
		if beforeOK && afterOK {
			return i, true
		}
		start = i + len(token)
	}
}

// assignmentEq finds the '=' of an assignment whose key is key.
// Handles `key =`, `input:key =` and `["input.key"] =` without a parser.
func assignmentEq(line, key string) (int, bool) {
	code, _ := splitComment(line, []string{"#", "//"})
	eq := strings.IndexByte(code, '=')
	if eq < 0 {
		return 0, false
	}
	keyPart := trim(code[:eq])
	token := keyPart
	if i := strings.LastIndexAny(keyPart, ":."); i >= 0 {
		token = keyPart[i+1:]
	}
	token = trim(strings.TrimFunc(trim(token), func(c rune) bool {
		return c == '"' || c == '\'' || c == '[' || c == ']'
	}))
	if token == key {
		return eq, true
	}
	return 0, false
}

// keyValueEq is like assignmentEq, but finds key anywhere on the line first.
// Needed for Lua lines such as `hl.config({ input = { kb_options = "..." } })`.
func keyValueEq(line, key string) (int, bool) {
	code, _ := splitComment(line, []string{"#", "--"})
	idx, ok := findToken(code, key)
	if !ok {
		return 0, false
	}
	rest, ok := getFrom(code, idx+len(key))
	if !ok {
		return 0, false
	}
	rel := strings.IndexByte(rest, '=')
	if rel < 0 {
		return 0, false
	}
	return idx + len(key) + rel, true
}

func unquote(value string) (string, rune, bool) {
	t := trim(value)
	if len(t) >= 2 {
		first, _ := utf8.DecodeRuneInString(t)
		last, _ := utf8.DecodeLastRuneInString(t)
		if (first == '"' || first == '\'') && last == first {
			return t[1 : len(t)-1], first, true
		}
	}
	return t, 0, false
}

func unquoteStr(value string) string {
	s, _, _ := unquote(value)
	return s
}

// findQuoted returns (start, end, quote) where end is the index of the
// closing quote.
func findQuoted(text string) (int, int, rune, bool) {
	start := -1
	var quote rune
	rest := 0
	for i, ch := range text {
		if ch == '"' || ch == '\'' {
			start, quote = i, ch
			rest = i + utf8.RuneLen(ch)
			break
		}
	}
	if start < 0 {
		return 0, 0, 0, false
	}
	escaped := false
	for i, ch := range text[rest:] {
		i += rest
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == quote {
			return start, i, quote, true
		}
	}
	return 0, 0, 0, false
}

func pickBase(existing, full string) string {
	if trim(existing) == "" {
		return full
	}
	return existing
}

// mergeFirstQuotedValue merges add into the first quoted value on the line
// (Niri's `options "..."`).
func mergeFirstQuotedValue(line, add, full string) (string, bool) {
	start, end, quote, ok := findQuoted(line)
	if !ok {
		return "", false
	}
	existing := line[start+1 : end]
	merged := XkbOptionsMerge(pickBase(existing, full), add)
	if merged == existing {
		return line, true
	}
	return line[:start+1] + util.EscapeQuoted(merged, quote) + line[end:], true
}

// mergeAssignmentQuoted merges add into the quoted value that follows the
// first '='.
func mergeAssignmentQuoted(line, add, full string) (string, bool) {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return "", false
	}
	after := line[eq+1:]
	relStart, relEnd, quote, ok := findQuoted(after)
	if !ok {
		return "", false
	}
	start := eq + 1 + relStart
	end := eq + 1 + relEnd
	existing := line[start+1 : end]
	merged := XkbOptionsMerge(pickBase(existing, full), add)
	if merged == existing {
		return line, true
	}
	return line[:start+1] + util.EscapeQuoted(merged, quote) + line[end:], true
}

/* ---------------- XKB option list ---------------- */

func XkbOptionsSplit(options string) []string {
	out := []string{}
	for _, s := range strings.Split(options, ",") {
		s = trim(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func XkbOptionsContain(options, wanted string) bool {
	for _, o := range XkbOptionsSplit(options) {
		if o == wanted {
			return true
		}
	}
	return false
}

func containsStr(list []string, s string) bool {
	for _, o := range list {
		if o == s {
			return true
		}
	}
	return false
}

// XkbOptionsMerge appends add if missing, preserving order and removing
// duplicates.
func XkbOptionsMerge(existing, add string) string {
	out := []string{}
	for _, opt := range XkbOptionsSplit(existing) {
		if !containsStr(out, opt) {
			out = append(out, opt)
		}
	}
	for _, opt := range XkbOptionsSplit(add) {
		if !containsStr(out, opt) {
			out = append(out, opt)
		}
	}
	return strings.Join(out, ",")
}

/* ---------------- desktop config editors ---------------- */

// rewriteAssignedValue builds the replacement line shared by the hypr, sway
// and environment.d editors: prefix + ws + (re-quoted) merged value + comment.
func rewriteAssignedValue(prefix, ws, merged string, quote rune, quoted bool, comment string) string {
	value := merged
	if quoted {
		q := string(quote)
		value = q + util.EscapeQuoted(merged, quote) + q
	}
	newLine := prefix + ws + value
	if comment != "" {
		newLine += " " + comment
	}
	return newLine
}

// EditHyprConf edits Hyprland hyprlang config: `kb_options = ...`,
// `input:kb_options = ...` or a `kb_options` line inside an `input {}` block.
func EditHyprConf(text, add, full string) (string, bool) {
	var out strings.Builder
	changed := false
	found := false

	for _, line := range splitLinesCRLF(text) {
		if IsActiveLine(line) {
			if eq, ok := keyValueEq(line, "kb_options"); ok {
				code, comment := splitComment(line, []string{"#"})
				after, _ := getFrom(code, eq+1)
				ws := leadingWS(after)
				raw := trim(after)
				existing, quote, quoted := unquote(raw)
				merged := XkbOptionsMerge(pickBase(existing, full), add)
				found = true
				if merged == existing {
					out.WriteString(line)
				} else {
					changed = true
					out.WriteString(rewriteAssignedValue(code[:eq+1], ws, merged, quote, quoted, comment))
				}
				out.WriteByte('\n')
				continue
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}

	if !found {
		s := out.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteByte('\n')
		}
		out.WriteString("\n# scrollock-rgb: make ScrollLock a real Mod3 modifier\n")
		out.WriteString("input {\n")
		out.WriteString("    kb_options = " + full + "\n")
		out.WriteString("}\n")
		changed = true
	}
	return out.String(), changed
}

// EditHyprLua edits Hyprland's newer Lua config
// (`hl.config({ input = { kb_options = "..." } })`).
func EditHyprLua(text, add, full string) (string, bool) {
	var out strings.Builder
	changed := false
	found := false

	for _, line := range splitLinesCRLF(text) {
		if IsActiveLine(line) && strings.Contains(line, "kb_options") {
			if _, ok := keyValueEq(line, "kb_options"); ok {
				code, comment := splitComment(line, []string{"--"})
				if mergedLine, ok := mergeAssignmentQuoted(code, add, full); ok {
					found = true
					if mergedLine == code {
						out.WriteString(line)
					} else {
						changed = true
						out.WriteString(mergedLine)
						if comment != "" {
							out.WriteByte(' ')
							out.WriteString(comment)
						}
					}
					out.WriteByte('\n')
					continue
				}
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}

	if !found {
		s := out.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteByte('\n')
		}
		out.WriteString("\n-- scrollock-rgb: make ScrollLock a real Mod3 modifier\n")
		out.WriteString("hl.config({ input = { kb_options = \"" + util.EscapeQuoted(full, '"') + "\" } })\n")
		changed = true
	}
	return out.String(), changed
}

// EditSwayConf edits sway config: `xkb_options ...` rows, including inside
// `input {}` blocks.
func EditSwayConf(text, add, full string) (string, bool) {
	const key = "xkb_options"
	var out strings.Builder
	changed := false
	found := false

	for _, line := range splitLinesCRLF(text) {
		if IsActiveLine(line) {
			code, comment := splitComment(line, []string{"#"})
			if idx, ok := findToken(code, key); ok {
				after, _ := getFrom(code, idx+len(key))
				ws := leadingWS(after)
				raw := trim(after)
				existing, quote, quoted := unquote(raw)
				merged := XkbOptionsMerge(pickBase(existing, full), add)
				found = true
				if merged == existing {
					out.WriteString(line)
				} else {
					changed = true
					out.WriteString(rewriteAssignedValue(code[:idx+len(key)], ws, merged, quote, quoted, comment))
				}
				out.WriteByte('\n')
				continue
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}

	if !found {
		s := out.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteByte('\n')
		}
		out.WriteString("\n# scrollock-rgb: make ScrollLock a real Mod3 modifier\n")
		out.WriteString("input \"type:keyboard\" xkb_options " + full + "\n")
		changed = true
	}
	return out.String(), changed
}

// EditKxkbrc edits KDE Plasma `~/.config/kxkbrc`.
func EditKxkbrc(text, add, full string) (string, bool) {
	lines := append([]string{}, splitLinesCRLF(text)...)
	sectionStart := -1
	sectionEnd := len(lines)
	inLayout := false
	optionIdx := -1

	for i, line := range lines {
		t := trim(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if inLayout {
				sectionEnd = i
				inLayout = false
			}
			if asciiEqFold(t, "[Layout]") {
				inLayout = true
				sectionStart = i
			}
		} else if inLayout && IsActiveLine(line) {
			if eq := strings.IndexByte(line, '='); eq >= 0 {
				if asciiEqFold(trim(line[:eq]), "Options") {
					optionIdx = i
				}
			}
		}
	}
	if inLayout {
		sectionEnd = len(lines)
	}

	if optionIdx >= 0 {
		line := lines[optionIdx]
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			eq = 0
		}
		existing := trim(line[eq+1:])
		base := existing
		if existing == "" {
			base = full
		}
		merged := XkbOptionsMerge(base, add)
		if merged == existing {
			return text, false
		}
		lines[optionIdx] = line[:eq] + "=" + merged
		return joinLinesNL(lines), true
	}

	value := "Options=" + full
	if sectionStart >= 0 {
		idx := sectionEnd
		if idx > len(lines) {
			idx = len(lines)
		}
		lines = insertLine(lines, idx, value)
	} else {
		if lastIsNonEmpty(lines) {
			lines = append(lines, "")
		}
		lines = append(lines, "[Layout]", value)
	}
	return joinLinesNL(lines), true
}

// EditNiriKdl edits niri's KDL config
// (`input { keyboard { xkb { options "..." } } }`).
func EditNiriKdl(text, add, full string) (string, bool) {
	lines := append([]string{}, splitLinesCRLF(text)...)
	quotedFull := util.EscapeQuoted(full, '"')

	position := func(pred func(t string) bool) int {
		for i, line := range lines {
			if IsActiveLine(line) && pred(trim(line)) {
				return i
			}
		}
		return -1
	}

	// Existing `xkb { ... }` block: edit or insert its options line.
	if open := position(func(t string) bool {
		return t == "xkb {" || strings.HasPrefix(t, "xkb {") ||
			(strings.HasPrefix(t, "xkb ") && strings.HasSuffix(t, "{"))
	}); open >= 0 {
		child := leadingWS(lines[open]) + "    "
		depth := 0
		closeIdx := len(lines)
		for i := open; i < len(lines); i++ {
			code, _ := splitComment(lines[i], []string{"//"})
			depth += strings.Count(code, "{")
			depth -= strings.Count(code, "}")
			if depth <= 0 && i > open {
				closeIdx = i
				break
			}
		}

		found := false
		changed := false
		for i := open + 1; i < closeIdx; i++ {
			line := lines[i]
			code, _ := splitComment(line, []string{"//"})
			if _, ok := findToken(code, "options"); IsActiveLine(line) && ok {
				if merged, ok := mergeFirstQuotedValue(line, add, full); ok {
					found = true
					if merged != line {
						lines[i] = merged
						changed = true
					}
					break
				}
			}
		}
		if !found {
			lines = insertLine(lines, open+1, child+"options \""+quotedFull+"\"")
			changed = true
		}
		return joinLinesNL(lines), changed
	}

	// Existing keyboard block, but no xkb block.
	if open := position(func(t string) bool {
		return t == "keyboard {" || strings.HasPrefix(t, "keyboard {")
	}); open >= 0 {
		child := leadingWS(lines[open]) + "    "
		lines = insertLine(lines, open+1, child+"xkb {")
		lines = insertLine(lines, open+2, child+"    options \""+quotedFull+"\"")
		lines = insertLine(lines, open+3, child+"}")
		return joinLinesNL(lines), true
	}

	// Existing input block, but no keyboard block.
	if open := position(func(t string) bool {
		return t == "input {" || strings.HasPrefix(t, "input {")
	}); open >= 0 {
		child := leadingWS(lines[open]) + "    "
		lines = insertLine(lines, open+1, child+"keyboard {")
		lines = insertLine(lines, open+2, child+"    xkb {")
		lines = insertLine(lines, open+3, child+"        options \""+quotedFull+"\"")
		lines = insertLine(lines, open+4, child+"    }")
		lines = insertLine(lines, open+5, child+"}")
		return joinLinesNL(lines), true
	}

	// Fresh config.
	if lastIsNonEmpty(lines) {
		lines = append(lines, "")
	}
	lines = append(lines,
		"// scrollock-rgb: make ScrollLock a real Mod3 modifier",
		"input {",
		"    keyboard {",
		"        xkb {",
		"            options \""+quotedFull+"\"",
		"        }",
		"    }",
		"}",
	)
	return joinLinesNL(lines), true
}

// EditEnvd edits `~/.config/environment.d/*.conf`: `XKB_DEFAULT_OPTIONS=...`.
func EditEnvd(text, add, full string) (string, bool) {
	var out strings.Builder
	changed := false
	found := false

	for _, line := range splitLinesCRLF(text) {
		if IsActiveLine(line) {
			if eq, ok := assignmentEq(line, "XKB_DEFAULT_OPTIONS"); ok {
				code, comment := splitComment(line, []string{"#"})
				after, _ := getFrom(code, eq+1)
				ws := leadingWS(after)
				raw := trim(after)
				existing, quote, quoted := unquote(raw)
				merged := XkbOptionsMerge(pickBase(existing, full), add)
				found = true
				if merged == existing {
					out.WriteString(line)
				} else {
					changed = true
					out.WriteString(rewriteAssignedValue(code[:eq+1], ws, merged, quote, quoted, comment))
				}
				out.WriteByte('\n')
				continue
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}

	if !found {
		s := out.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteByte('\n')
		}
		out.WriteString("\n# scrollock-rgb: make ScrollLock a real Mod3 modifier\n")
		out.WriteString("XKB_DEFAULT_OPTIONS=" + full + "\n")
		changed = true
	}
	return out.String(), changed
}

func positionTrimmed(lines []string, want string) int {
	for i, l := range lines {
		if trim(l) == want {
			return i
		}
	}
	return -1
}

// EditXprofile edits `~/.xprofile` / `~/.xsessionrc`. A tagged block makes it
// safe to update.
func EditXprofile(text, add, full string) (string, bool) {
	lines := append([]string{}, splitLinesCRLF(text)...)
	begin := positionTrimmed(lines, XprofileBegin)
	end := positionTrimmed(lines, XprofileEnd)

	if begin >= 0 && end >= 0 && begin < end {
		block := strings.Join(lines[begin:end+1], "\n")
		existing := XprofileOptionsFromText(block)
		base := existing
		if trim(existing) == "" {
			base = full
		}
		merged := XkbOptionsMerge(base, add)
		newLine := "setxkbmap -option \"" + util.EscapeQuoted(merged, '"') + "\""
		inner := lines[begin+1 : end]
		if len(inner) == 1 && inner[0] == newLine && merged == existing {
			return text, false
		}
		repl := make([]string, 0, len(lines)-len(inner)+1)
		repl = append(repl, lines[:begin+1]...)
		repl = append(repl, newLine)
		repl = append(repl, lines[end:]...)
		return joinLinesNL(repl), true
	}

	if lastIsNonEmpty(lines) {
		lines = append(lines, "")
	}
	lines = append(lines, XprofileBegin,
		"setxkbmap -option \""+util.EscapeQuoted(full, '"')+"\"",
		XprofileEnd)
	return joinLinesNL(lines), true
}

/* ---------------- config readers ---------------- */

func HyprOptionsFromText(text string) string {
	for _, line := range splitLinesCRLF(text) {
		if !IsActiveLine(line) || !strings.Contains(line, "kb_options") {
			continue
		}
		eq, ok := keyValueEq(line, "kb_options")
		if !ok {
			continue
		}
		code, _ := splitComment(line, []string{"#", "--"})
		after, _ := getFrom(code, eq+1)
		if start, end, _, ok := findQuoted(after); ok {
			return after[start+1 : end]
		}
		raw := trim(after)
		if raw != "" {
			return unquoteStr(raw)
		}
	}
	return ""
}

func SwayOptionsFromText(text string) string {
	for _, line := range splitLinesCRLF(text) {
		if !IsActiveLine(line) {
			continue
		}
		code, _ := splitComment(line, []string{"#"})
		idx, ok := findToken(code, "xkb_options")
		if !ok {
			continue
		}
		after, _ := getFrom(code, idx+len("xkb_options"))
		after = trim(after)
		if after != "" {
			return unquoteStr(after)
		}
	}
	return ""
}

func KdeOptionsFromText(text string) string {
	inLayout := false
	for _, line := range splitLinesCRLF(text) {
		t := trim(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			inLayout = asciiEqFold(t, "[Layout]")
			continue
		}
		if inLayout && IsActiveLine(line) {
			if eq := strings.IndexByte(line, '='); eq >= 0 {
				if asciiEqFold(trim(line[:eq]), "Options") {
					return trim(line[eq+1:])
				}
			}
		}
	}
	return ""
}

func NiriOptionsFromText(text string) string {
	for _, line := range splitLinesCRLF(text) {
		if !IsActiveLine(line) {
			continue
		}
		if _, ok := findToken(line, "options"); ok {
			if start, end, _, ok := findQuoted(line); ok {
				return line[start+1 : end]
			}
		}
	}
	return ""
}

func EnvdOptionsFromText(text string) string {
	for _, line := range splitLinesCRLF(text) {
		if !IsActiveLine(line) {
			continue
		}
		if _, ok := assignmentEq(line, "XKB_DEFAULT_OPTIONS"); ok {
			if eq := strings.IndexByte(line, '='); eq >= 0 {
				return unquoteStr(line[eq+1:])
			}
		}
	}
	return ""
}

func XprofileOptionsFromText(text string) string {
	lines := splitLinesCRLF(text)
	begin := positionTrimmed(lines, XprofileBegin)
	end := positionTrimmed(lines, XprofileEnd)
	if begin >= 0 && end >= 0 && begin < end {
		for _, line := range lines[begin+1 : end] {
			if opts, ok := ExtractSetxkbmapOptions(line); ok {
				return opts
			}
		}
	}
	last := ""
	for _, l := range lines {
		if !IsActiveLine(l) {
			continue
		}
		if opts, ok := ExtractSetxkbmapOptions(l); ok {
			last = opts
		}
	}
	return last
}

func ExtractSetxkbmapOptions(line string) (string, bool) {
	if _, ok := findToken(line, "setxkbmap"); !ok {
		return "", false
	}
	idx, ok := findToken(line, "-option")
	if !ok {
		idx, ok = findToken(line, "-options")
		if !ok {
			return "", false
		}
	}
	after := line[idx:]
	if i := strings.IndexFunc(after, unicode.IsSpace); i >= 0 {
		_, w := utf8.DecodeRuneInString(after[i:])
		after = after[i+w:]
	} else {
		after = ""
	}
	raw := trim(after)
	if raw == "" {
		return "", false
	}
	return unquoteStr(raw), true
}

/* ---------------- command output parsers ---------------- */

func ParseHyprGetoption(output string) string {
	for _, line := range splitLinesCRLF(output) {
		t := trim(line)
		if rest, ok := strings.CutPrefix(t, "str:"); ok {
			return unquoteStr(rest)
		}
	}
	return ""
}

func ParseSetxkbmapOptions(output string) string {
	for _, line := range splitLinesCRLF(output) {
		t := trim(line)
		if rest, ok := strings.CutPrefix(t, "options:"); ok {
			return trim(rest)
		}
	}
	return ""
}

func ParseGsettingsList(output string) []string {
	out := []string{}
	var current strings.Builder
	inString := false
	escaped := false
	for _, ch := range output {
		if inString {
			if escaped {
				current.WriteRune(ch)
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '\'' {
				out = append(out, current.String())
				current.Reset()
				inString = false
			} else {
				current.WriteRune(ch)
			}
		} else if ch == '\'' {
			inString = true
		}
	}
	return out
}

var gsettingsEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)

func FormatGsettingsList(options []string) string {
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = "'" + gsettingsEscaper.Replace(o) + "'"
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}
