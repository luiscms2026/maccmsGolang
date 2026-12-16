package memberasr

// MIMEAllowlist is the content-sniffed audio MIME whitelist (v11
// MemberAsrService::MIME_ALLOWLIST). A browser MediaRecorder's webm is often
// sniffed as video/webm, hence both audio/webm and video/webm appear; audio/wav
// and audio/x-wav (and the two flac spellings) cover the finfo variation.
var MIMEAllowlist = []string{
	"audio/webm", "video/webm", "audio/ogg", "audio/mpeg", "audio/mp4", "audio/x-m4a", "video/mp4",
	"audio/wav", "audio/x-wav", "audio/flac", "audio/x-flac",
}

// mimeAllowSet is the allowlist as a lookup set, built once.
var mimeAllowSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(MIMEAllowlist))
	for _, v := range MIMEAllowlist {
		m[v] = struct{}{}
	}
	return m
}()

// mimeAllowed reports whether a sniffed MIME type is permitted.
func mimeAllowed(mime string) bool {
	_, ok := mimeAllowSet[mime]
	return ok
}

// MIMEDetector sniffs the content type of audio bytes (v11
// finfo(FILEINFO_MIME_TYPE)). It is injectable so tests control the sniff and
// the integrator can swap in a finfo-equivalent detector; the zero value at
// wiring time is replaced with DetectMIME.
type MIMEDetector func(audio []byte) string

// DetectMIME is the default detector: magic-byte sniffing of the whitelist
// audio families — WebM/Matroska, Ogg, MP3, MP4/M4A, WAV and FLAC — the Go
// equivalent of finfo(FILEINFO_MIME_TYPE) for the ASR whitelist.
//
// Unlike net/http.DetectContentType it maps Ogg → audio/ogg, WAV → audio/wav
// and FLAC → audio/flac (all whitelist members) instead of application/ogg,
// audio/wave and application/octet-stream, so the default path accepts the
// formats the allowlist promises. Anything unrecognised returns "" and is
// rejected (422) by Transcribe — the ASR allowlist is fail-closed.
func DetectMIME(audio []byte) string {
	switch {
	case hasMagic(audio, 0x1A, 0x45, 0xDF, 0xA3): // EBML: WebM / Matroska
		return "video/webm"
	case hasMagic(audio, 'O', 'g', 'g', 'S'): // Ogg (Vorbis/Opus/FLAC)
		return "audio/ogg"
	case hasMagic(audio, 'f', 'L', 'a', 'C'): // native FLAC
		return "audio/flac"
	case hasMagic(audio, 'I', 'D', '3'): // MP3 with an ID3v2 tag
		return "audio/mpeg"
	case hasMagic(audio, 'R', 'I', 'F', 'F') && waveAt(audio, 8): // WAV (RIFF/WAVE)
		return "audio/wav"
	case hasMagic(audio, 'R', 'F', '6', '4') && waveAt(audio, 8): // RF64 WAV
		return "audio/wav"
	case hasMagic(audio, 'R', 'I', 'F', 'X') && waveAt(audio, 8): // big-endian RIFF WAV
		return "audio/wav"
	case len(audio) > 8 && audio[4] == 'f' && audio[5] == 't' && audio[6] == 'y' && audio[7] == 'p':
		return mp4MIME(audio) // ISO base media (MP4 / M4A)
	case isMPEGFrameSync(audio): // MP3 without an ID3 tag
		return "audio/mpeg"
	default:
		return ""
	}
}

// hasMagic reports whether audio starts with the given magic bytes.
func hasMagic(audio []byte, magic ...byte) bool {
	if len(audio) < len(magic) {
		return false
	}
	for i, b := range magic {
		if audio[i] != b {
			return false
		}
	}
	return true
}

// waveAt reports whether audio has "WAVE" at offset off (the RIFF form type).
func waveAt(audio []byte, off int) bool {
	return len(audio) >= off+4 &&
		audio[off] == 'W' && audio[off+1] == 'A' && audio[off+2] == 'V' && audio[off+3] == 'E'
}

// mp4MIME resolves the MIME for an ISO base media file from its major brand
// (bytes 8..12). M4A/M4B/M4P are audio-only → audio/mp4; everything else is
// reported video/mp4. Both are whitelist members and both map to the `.m4a`
// extension upstream, so the distinction only affects the sniffed MIME label.
func mp4MIME(audio []byte) string {
	if len(audio) < 12 {
		return "video/mp4"
	}
	switch string(audio[8:12]) {
	case "M4A ", "M4B ", "M4P ":
		return "audio/mp4"
	default:
		return "video/mp4"
	}
}

// isMPEGFrameSync reports whether audio starts with a valid MPEG audio frame
// sync (11 sync bits set, a non-reserved version and a non-reserved layer),
// mirroring libmagic's MP3 detection for tagless files.
func isMPEGFrameSync(audio []byte) bool {
	if len(audio) < 2 || audio[0] != 0xFF {
		return false
	}
	b := audio[1]
	if b&0xE0 != 0xE0 { // top 3 bits must be the 111 sync pattern
		return false
	}
	if b&0x18 == 0x08 { // MPEG version "01" is reserved
		return false
	}
	if b&0x06 == 0x00 { // layer "00" is reserved
		return false
	}
	return true
}
