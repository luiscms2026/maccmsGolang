package mail

import "context"

// Config is the config.mail scope the mail slice needs, mirroring v11
// ConfigService's mail scope defaults
// (app/common/service/ConfigService.php:1587-1625). Zero values mean "apply the
// v11 default" for the numeric fields; Driver's zero value ("") is meaningful
// (not configured), so it is NOT defaulted here.
type Config struct {
	// Driver is config.mail.driver. Empty string means "not configured" (v11
	// issue #711: an empty driver refuses verification-code sends with
	// mail_not_configured). Unlike the numeric fields it has no service-side
	// default: the empty value is a deliberate "disabled" marker.
	Driver string
	Host   string // config.mail.host (default "")
	Port   int    // config.mail.port (default 587)
	// Encryption is config.mail.encryption (default "auto"; "", "ssl", "tls",
	// "auto").
	Encryption  string
	Username    string // config.mail.username
	Password    string // config.mail.password (secret; never echoed)
	FromAddress string // config.mail.from_address
	FromName    string // config.mail.from_name

	// VerifyCodeRateMax / VerifyCodeRateWindow mirror config.mail
	// verify_code_rate_max (default 1) / verify_code_rate_window (default 60):
	// the per-target fixed-window verification-code send limit.
	VerifyCodeRateMax    int
	VerifyCodeRateWindow int
	// VerifyCodeTTLSeconds mirrors verify_code_ttl_seconds (default 300).
	VerifyCodeTTLSeconds int
	// VerifyCodeMaxAttempts mirrors verify_code_max_attempts (default 5): the
	// wrong-code attempt cap after which the row is invalidated.
	VerifyCodeMaxAttempts int
	// HourlyLimit mirrors hourly_limit (default 500): the global per-hour send
	// cap.
	HourlyLimit int

	// TestTo mirrors test_to (default test@qq.com): the recipient used when the
	// test-connection request body omits `to`.
	TestTo string
	// TestRateMax / TestRateWindow mirror test_rate_max (default 3) /
	// test_rate_window (default 60): the per-admin test-connection limit.
	TestRateMax    int
	TestRateWindow int

	// UnsubscribeSecret mirrors unsubscribe_secret: the HMAC key for
	// unsubscribe tokens. It is a secret field; this slice only reads it.
	UnsubscribeSecret string

	// Template override block (template_override_enabled + per-scene subject/
	// body). Empty strings fall back to builtin text; the i18n domain owns the
	// exact builtin strings.
	TemplateOverrideEnabled       bool
	TemplateVerifyRegisterSubject string
	TemplateVerifyRegisterBody    string
	TemplateVerifyFindPwdSubject  string
	TemplateVerifyFindPwdBody     string
	TemplateVerifyBindSubject     string
	TemplateVerifyBindBody        string
	TemplateTestSubject           string
	TemplateTestBody              string

	// SiteName / SiteURL mirror config.site name/url, used only for template
	// placeholders ({site_name}) and unsubscribe URL building.
	SiteName string
	SiteURL  string
}

// ConfigSource is the read-only configuration boundary. The integrator wires
// the shared config store (01 config domain); tests use a fixed double. MailConfig
// returns the mail scope (defaults applied by the caller, see withDefaults).
type ConfigSource interface {
	MailConfig(ctx context.Context) (Config, error)
}

// v11 ConfigService mail-scope defaults, reproduced so a zero-valued Config is
// normalized deterministically. Driver and the template fields intentionally
// have no default (their zero value is a meaningful "not set" state).
const (
	defaultPort                  = 587
	defaultEncryption            = "auto"
	defaultVerifyCodeRateMax     = 1
	defaultVerifyCodeRateWindow  = 60
	defaultVerifyCodeTTLSeconds  = 300
	defaultVerifyCodeMaxAttempts = 5
	defaultHourlyLimit           = 500
	defaultTestRateMax           = 3
	defaultTestRateWindow        = 60
	defaultTestTo                = "test@qq.com"
)

// withDefaults returns a copy of c with every zero-valued numeric field (and
// TestTo when empty) replaced by its v11 default. Driver and the template
// strings are passed through unchanged.
func (c Config) withDefaults() Config {
	if c.Port == 0 {
		c.Port = defaultPort
	}
	if c.Encryption == "" {
		c.Encryption = defaultEncryption
	}
	if c.VerifyCodeRateMax == 0 {
		c.VerifyCodeRateMax = defaultVerifyCodeRateMax
	}
	if c.VerifyCodeRateWindow == 0 {
		c.VerifyCodeRateWindow = defaultVerifyCodeRateWindow
	}
	if c.VerifyCodeTTLSeconds == 0 {
		c.VerifyCodeTTLSeconds = defaultVerifyCodeTTLSeconds
	}
	if c.VerifyCodeMaxAttempts == 0 {
		c.VerifyCodeMaxAttempts = defaultVerifyCodeMaxAttempts
	}
	if c.HourlyLimit == 0 {
		c.HourlyLimit = defaultHourlyLimit
	}
	if c.TestRateMax == 0 {
		c.TestRateMax = defaultTestRateMax
	}
	if c.TestRateWindow == 0 {
		c.TestRateWindow = defaultTestRateWindow
	}
	if c.TestTo == "" {
		c.TestTo = defaultTestTo
	}
	return c
}
