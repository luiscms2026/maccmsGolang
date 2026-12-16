package templatepkg

import (
	"regexp"
	"strings"
)

// This file mirrors v11 TemplateEditContentGuard: the content check applied to
// non-twig editable files (.js/.css/.xml) before they are saved. Those files are
// served as static resources and never executed, but they must not smuggle
// server-side code. .twig files are not checked here — they go through the Gate.
//
// The v11 regex /<\?(?!xml[\s-])|<%|<script[^>]*language\s*=\s*["']?php|\{php\}/i
// uses a negative lookahead (not supported by RE2), so the PHP-open-tag rule is
// split into the regex below (for <script … language=php) plus a manual scan
// (hasPHPOpenTag) that admits XML declarations / processing instructions while
// rejecting every other "<?".

// serverScriptPattern matches "<script … language=php" (quotes optional). It is
// applied to the lowercased content, so the php literal is already lowercase.
var serverScriptPattern = regexp.MustCompile(`<script[^>]*language\s*=\s*["']?php`)

// hasServerCode reports whether content contains server-side code (v11
// TemplateEditContentGuard::hasServerCode).
func hasServerCode(content string) bool {
	lower := strings.ToLower(content)
	if serverScriptPattern.MatchString(lower) {
		return true
	}
	if strings.Contains(lower, "<%") {
		return true
	}
	if strings.Contains(lower, "{php}") {
		return true
	}
	return hasPHPOpenTag(lower)
}

// hasPHPOpenTag reports a PHP open tag ("<?") that is not an XML declaration
// ("<?xml" followed by whitespace or '-') nor an XML stylesheet processing
// instruction ("<?xml-stylesheet"). It reproduces v11's /<\?(?!xml[\s-])/i.
func hasPHPOpenTag(lower string) bool {
	for i := 0; i+1 < len(lower); i++ {
		if lower[i] != '<' || lower[i+1] != '?' {
			continue
		}
		rest := lower[i+2:]
		if strings.HasPrefix(rest, "xml") {
			after := rest[3:]
			if after == "" {
				// Bare "<?xml" (no separator) is not a valid XML declaration
				// and is rejected, matching the v11 lookahead.
				return true
			}
			if isSpaceOrDash(after[0]) {
				continue // XML declaration / processing instruction: allowed.
			}
			return true
		}
		return true
	}
	return false
}

// isSpaceOrDash reports whether c is a regex \s character or '-'.
func isSpaceOrDash(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', '\v', '-':
		return true
	}
	return false
}
