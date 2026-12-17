package upload

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// dangerousMIMENeedles mirrors v11 UploadService::DANGEROUS_MIME_NEEDLES: the
// second-line blacklist for non-image types whose claimed extension already
// passed the whitelist but whose content is genuinely a script/executable. It
// is matched as a substring (not exact) because the same script family reports
// different MIME strings across finfo versions/platforms. It is shared with
// PresignService (which applies the same check to the client-declared
// content_type, since presigned bytes never reach the server).
var dangerousMIMENeedles = []string{
	"php", "x-sh", "x-shellscript", "x-executable", "x-elf",
	"x-dosexec", "x-msdownload", "x-python", "x-perl", "text/html",
}

// activeContentTypes mirrors v11 UploadContentType::ACTIVE: document types a
// browser executes as script when opened same-origin (stored-XSS, issue #1092).
var activeContentTypes = map[string]bool{
	"image/svg+xml":            true,
	"text/html":                true,
	"application/xhtml+xml":    true,
	"text/javascript":          true,
	"application/javascript":   true,
	"application/x-javascript": true,
	"text/ecmascript":          true,
	"application/ecmascript":   true,
}

// xmlContentTypes are allowed only when the extension is `xml` (v11
// UploadContentType::XML): XML can be served as XHTML and execute script.
var xmlContentTypes = map[string]bool{
	"text/xml":        true,
	"application/xml": true,
}

// contentTypeByExtension mirrors v11 UploadContentType::BY_EXTENSION: the fixed
// object-storage Content-Type for each whitelisted non-image extension. `xml`
// is deliberately absent so it falls through to application/octet-stream (XML
// can execute as XHTML in a browser), and off-table extensions likewise land on
// application/octet-stream so the storage layer never sniffs the content.
var contentTypeByExtension = map[string]string{
	"zip": "application/zip", "rar": "application/vnd.rar", "7z": "application/x-7z-compressed",
	"pdf": "application/pdf", "txt": "text/plain; charset=utf-8", "csv": "text/csv; charset=utf-8",
	"json": "application/json", "doc": "application/msword",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xls":  "application/vnd.ms-excel",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"ppt":  "application/vnd.ms-powerpoint",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"wps":  "application/vnd.ms-works", "torrent": "application/x-bittorrent",
	"srt": "text/plain; charset=utf-8", "vtt": "text/vtt; charset=utf-8",
	"ass": "text/plain; charset=utf-8", "ssa": "text/plain; charset=utf-8",
	"sbv": "text/plain; charset=utf-8", "rm": "application/vnd.rn-realmedia",
	"rmvb": "application/vnd.rn-realmedia-vbr", "avi": "video/x-msvideo",
	"mkv": "video/x-matroska", "mp4": "video/mp4", "mp3": "audio/mpeg",
}

// scriptSignature ports v11 UploadService::SCRIPT_SIGNATURE (v10 Upload.php
// head/tail scan): the head and tail 512 bytes are scanned for ASP/PHP-style
// tags and script markers, matching the original bytes (case-insensitive for
// the script words). It catches a media header with a trailing script payload
// that finfo still reports as video/mp4.
var scriptSignature = regexp.MustCompile(`(?is)<%.*?\(.*?\).*?%>|<\?.*?\(.*?\).*?\?>|<script|/script>`)

// signatureScanBytes is v11 SIGNATURE_SCAN_BYTES: the head/tail sample width.
const signatureScanBytes = 512

// originalNameMaxLength is the annex.original_name column width (migration
// 20260919000101), used to truncate the display name.
const originalNameMaxLength = 255

// detectMime returns the finfo(FILEINFO_MIME_TYPE)-equivalent real MIME of the
// content, normalised to a lowercased bare type (no parameters), matching
// UploadContentType::normalize. Unrecognised content falls back to
// application/octet-stream like finfo's false branch.
func detectMime(b []byte) string {
	return normalizeMIME(mimetype.Detect(b).String())
}

// normalizeMIME lowercases and strips parameters from a MIME string
// ("TEXT/HTML; charset=…" → "text/html").
func normalizeMIME(m string) string {
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	return strings.ToLower(strings.TrimSpace(m))
}

// hasDangerousMIME reports whether the (already normalised) MIME contains any
// of the dangerous needles.
func hasDangerousMIME(m string) bool {
	for _, needle := range dangerousMIMENeedles {
		if strings.Contains(m, needle) {
			return true
		}
	}
	return false
}

// isActiveContent reports whether the normalised MIME is an executable document
// (v11 UploadContentType::isActive): the ACTIVE set, or an XML type whose
// extension is not `xml`.
func isActiveContent(mime, ext string) bool {
	if activeContentTypes[mime] {
		return true
	}
	return xmlContentTypes[mime] && strings.ToLower(ext) != "xml"
}

// hasScriptSignature reports whether the head/tail sample contains a script
// signature (v11 hasScriptSignature): the whole content under 2×512 bytes, else
// the first and last 512 bytes concatenated.
func hasScriptSignature(b []byte) bool {
	var sample []byte
	if len(b) > signatureScanBytes*2 {
		sample = make([]byte, 0, signatureScanBytes*2)
		sample = append(sample, b[:signatureScanBytes]...)
		sample = append(sample, b[len(b)-signatureScanBytes:]...)
	} else {
		sample = b
	}
	return scriptSignature.Match(sample)
}

// contentTypeForExtension returns the fixed storage Content-Type for a
// whitelisted extension, defaulting to application/octet-stream (v11
// UploadContentType::forExtension).
func contentTypeForExtension(ext string) string {
	if ct, ok := contentTypeByExtension[strings.ToLower(ext)]; ok {
		return ct
	}
	return "application/octet-stream"
}

// extFromFilename returns the lowercased extension of a filename (no dot), or
// "" when there is none. It matches v11 pathinfo(PATHINFO_EXTENSION) for the
// last path segment.
func extFromFilename(filename string) string {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	ext := path.Ext(base)
	if ext == "" {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(ext, "."))
}

// basenameOfURLPath returns the last path segment of a URL's path (v11
// basename(parse_url($url, PHP_URL_PATH))), used as the original-name seed for
// storeRemoteImage. An unparsable URL yields the empty string, matching
// parse_url's false return.
func basenameOfURLPath(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Path == "" {
		return ""
	}
	return path.Base(parsed.Path)
}

// sanitizeOriginalName mirrors v11 UploadService::sanitizeOriginalName: strip
// directory components (defeats ../../ traversal in the display field, via
// basename after backslash→slash), strip ASCII control characters and NUL,
// truncate to the column width (by runes, so multi-byte names stay valid),
// and fall back to "file" when nothing readable remains.
func sanitizeOriginalName(raw string) string {
	name := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	// Strip ASCII control characters (0x00-0x1F) and DEL.
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	runes := []rune(b.String())
	if len(runes) > originalNameMaxLength {
		runes = runes[:originalNameMaxLength]
	}
	name = string(runes)
	if name == "" {
		return "file"
	}
	return name
}
