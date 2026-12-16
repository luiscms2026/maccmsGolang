package upload

// Config holds the upload-scope settings this slice reads, mirroring v11
// ConfigService scope "upload". The wiring layer builds it from the config
// table; DefaultConfig supplies the v11 factory values so tests and local dev
// share one shape. Per-call reads go through a provider so a changed config
// takes effect without rebuilding the service (v11 reads config on every call).
type Config struct {
	ImageExts         []string
	VideoCoverExts    []string
	SubtitleExts      []string
	AttachmentExts    []string
	MediaExts         []string
	ImageMaxSize      int64
	VideoCoverMaxSize int64
	SubtitleMaxSize   int64
	AttachmentMaxSize int64
	MediaMaxSize      int64
	PresignEnabled    bool
	PresignMaxSize    int64
	ImageQuality      int
}

// DefaultConfig returns the v11 factory defaults (ConfigService.php:2108-2122):
// image 5 MB / video_cover 5 MB / subtitle 2 MB / attachment 20 MB / media
// 100 MB, presign disabled with a 5 MB cap, image quality 85.
func DefaultConfig() Config {
	return Config{
		ImageExts:         []string{"jpg", "jpeg", "png", "gif", "webp"},
		VideoCoverExts:    []string{"jpg", "jpeg", "png", "webp"},
		SubtitleExts:      []string{"srt", "vtt", "ass"},
		AttachmentExts:    []string{"doc", "docx", "xls", "xlsx", "ppt", "pptx", "pdf", "wps", "txt", "rar", "zip", "torrent"},
		MediaExts:         []string{"rm", "rmvb", "avi", "mkv", "mp4", "mp3"},
		ImageMaxSize:      5 * 1024 * 1024,
		VideoCoverMaxSize: 5 * 1024 * 1024,
		SubtitleMaxSize:   2 * 1024 * 1024,
		AttachmentMaxSize: 20 * 1024 * 1024,
		MediaMaxSize:      100 * 1024 * 1024,
		PresignEnabled:    false,
		PresignMaxSize:    5 * 1024 * 1024,
		ImageQuality:      85,
	}
}

// extsFor returns the extension whitelist for type t, or nil for an unknown
// type (the caller already validated the type; a nil list just means nothing is
// allowed).
func (c Config) extsFor(t string) []string {
	switch t {
	case TypeImage:
		return c.ImageExts
	case TypeVideoCover:
		return c.VideoCoverExts
	case TypeSubtitle:
		return c.SubtitleExts
	case TypeAttachment:
		return c.AttachmentExts
	case TypeMedia:
		return c.MediaExts
	default:
		return nil
	}
}

// maxSizeFor returns the size cap for type t, or 0 for an unknown type.
func (c Config) maxSizeFor(t string) int64 {
	switch t {
	case TypeImage:
		return c.ImageMaxSize
	case TypeVideoCover:
		return c.VideoCoverMaxSize
	case TypeSubtitle:
		return c.SubtitleMaxSize
	case TypeAttachment:
		return c.AttachmentMaxSize
	case TypeMedia:
		return c.MediaMaxSize
	default:
		return 0
	}
}
