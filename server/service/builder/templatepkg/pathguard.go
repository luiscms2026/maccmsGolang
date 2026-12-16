package templatepkg

import (
	"crypto/sha1"
	"encoding/hex"
	"path"
	"regexp"
	"strings"
)

// This file mirrors v11 TemplateFilePathGuard and
// TemplateListService::isValidName (the path-safety and editable-extension
// whitelist shared by the online-edit entry). The storage sub-package already
// holds its own private isValidName/isSafeRelpath for the install write path;
// this package additionally needs the isEditable / hasDangerousExtension
// extension whitelist for the online-edit entry, so it re-states the pure path
// checks locally rather than widening the storage package's surface.

// dangerousExtPattern rejects any path segment ending in a php-family extension
// (php/phtml/phar/inc, optionally followed by one digit for versioned suffixes,
// then '.', '/' or end-of-string), mirroring v11
// TemplateFilePathGuard::hasDangerousExtension's
// /\.(?:php|phtml|phar|inc)\d?(?:\.|\/|\z)/i — the double-extension blacklist.
var dangerousExtPattern = regexp.MustCompile(`(?i)\.(?:php|phtml|phar|inc)\d?(?:\.|/|\z)`)

// isValidName mirrors v11 TemplateListService::isValidName
// (^[A-Za-z0-9_-]{1,60}\z). ASCII-only, so len(name) counts characters.
func isValidName(name string) bool {
	if name == "" || len(name) > 60 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// isSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: non-empty, no
// NUL byte, no backslash, no leading/trailing '/', and no empty/./.. segment.
func isSafeRelpath(relpath string) bool {
	if relpath == "" {
		return false
	}
	if strings.IndexByte(relpath, 0) >= 0 {
		return false
	}
	if strings.ContainsRune(relpath, '\\') {
		return false
	}
	if strings.HasPrefix(relpath, "/") || strings.HasSuffix(relpath, "/") {
		return false
	}
	for _, seg := range strings.Split(relpath, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// isEditable mirrors v11 TemplateFilePathGuard::isEditable: a .twig anywhere
// outside asset/, a .css/.js only under asset/, a .xml anywhere; the php-family
// executable extensions are rejected in every segment.
func isEditable(relpath string) bool {
	if !isSafeRelpath(relpath) {
		return false
	}
	if dangerousExtPattern.MatchString(relpath) {
		return false
	}
	if strings.HasSuffix(relpath, ".xml") {
		return true
	}
	if strings.HasPrefix(relpath, "asset/") {
		return strings.HasSuffix(relpath, ".css") || strings.HasSuffix(relpath, ".js")
	}
	return strings.HasSuffix(relpath, ".twig")
}

// extensionOf returns the file extension without the leading dot, defaulting to
// "txt" when there is none, mirroring v11 TemplatePackageService::extensionOf.
func extensionOf(relpath string) string {
	ext := path.Ext(relpath)
	if ext == "" {
		return "txt"
	}
	return ext[1:]
}

// relpathDigest returns the first 16 hex chars of sha1(relpath), mirroring v11
// TemplatePackageService::relpathDigest (used in the history snapshot filename).
func relpathDigest(relpath string) string {
	sum := sha1.Sum([]byte(relpath))
	return hex.EncodeToString(sum[:])[:16]
}

// isTwig reports whether relpath ends in .twig (case-insensitive), mirroring v11
// TemplatePackageService::isTwig.
func isTwig(relpath string) bool {
	return strings.HasSuffix(strings.ToLower(relpath), ".twig")
}

// isHistoryTimestamp reports whether ts is exactly 17 ASCII digits (v11
// rollbackFile's /^\d{17}\z/ gate).
func isHistoryTimestamp(ts string) bool {
	if len(ts) != 17 {
		return false
	}
	for _, r := range ts {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
