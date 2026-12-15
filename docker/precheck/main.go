// Command precheck is a configuration-only pre-check for the isolated test
// stack (MySQL + Valkey isolation, and RustFS minimal-permission object access).
//
// It never dials MySQL, Valkey, or RustFS, never creates buckets or objects,
// and never prints, logs, or transmits credential values. Secrets are checked
// for presence only. Configuration is read exclusively from the process
// environment; no .env, no real config files, no business data.
//
// The pre-check refuses to run (exits non-zero) when any required key is
// missing or malformed, so a test can never start against an incomplete or
// mispointed configuration.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the isolated test-stack configuration read from the environment.
// Secret fields are presence-checked only and are never exposed by any renderer.
type Config struct {
	// MySQL isolation (matches docker/compose.test.yml service env).
	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string // secret: presence-only
	DBName     string

	// Valkey isolation.
	ValkeyHost string
	ValkeyPort string

	// RustFS minimal-permission object access (single bucket, scoped keys).
	RustFSEndpoint     string
	RustFSBucket       string
	RustFSRegion       string
	RustFSAccessKey    string // secret: presence-only
	RustFSSecretKey    string // secret: presence-only
	RustFSPathStyle    string // optional
	RustFSReadTimeout  string // optional
	RustFSStallTimeout string // optional
}

// Check reports the verdict for a single configuration key. Detail never
// contains a secret value (secrets only ever carry "set" or "missing").
type Check struct {
	Key    string `json:"key"`
	Status string `json:"status"` // "ok" | "missing" | "invalid"
	Detail string `json:"detail,omitempty"`
}

// Report is the machine-readable result. It contains key names and verdicts
// only; no values of any kind, and no secrets.
type Report struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

const help = `precheck — MySQL/Valkey isolation + RustFS minimal-permission config pre-check

Reads configuration from the environment only. Never connects to MySQL, Valkey
or RustFS, never creates buckets or objects, never reads .env or real config,
and never prints credential values.

Required keys:
  DB_HOST DB_PORT DB_USER DB_PASSWORD DB_NAME
  VALKEY_HOST VALKEY_PORT
  RUSTFS_ENDPOINT RUSTFS_BUCKET RUSTFS_REGION
  RUSTFS_ACCESS_KEY RUSTFS_SECRET_KEY
Optional keys:
  RUSTFS_PATH_STYLE RUSTFS_READ_TIMEOUT RUSTFS_STALL_TIMEOUT

Flags:
  -json   emit machine-readable JSON instead of a text report

Exit status: 0 when all required keys are present and valid; 1 otherwise
(refuses to run against an incomplete or mispointed configuration).
`

func main() {
	jsonOut := flag.Bool("json", false, "emit machine-readable JSON")
	flag.Usage = func() { fmt.Fprint(os.Stderr, help) }
	flag.Parse()

	rep := checkConfig(loadConfig(os.Getenv))

	if *jsonOut {
		fmt.Println(renderJSON(rep))
	} else {
		fmt.Print(renderText(rep))
	}
	if !rep.OK {
		os.Exit(1)
	}
}

// loadConfig reads configuration from the supplied lookup function (os.Getenv
// in production; a synthetic map in tests).
func loadConfig(getenv func(string) string) Config {
	return Config{
		DBHost:     getenv("DB_HOST"),
		DBPort:     getenv("DB_PORT"),
		DBUser:     getenv("DB_USER"),
		DBPassword: getenv("DB_PASSWORD"),
		DBName:     getenv("DB_NAME"),

		ValkeyHost: getenv("VALKEY_HOST"),
		ValkeyPort: getenv("VALKEY_PORT"),

		RustFSEndpoint:     getenv("RUSTFS_ENDPOINT"),
		RustFSBucket:       getenv("RUSTFS_BUCKET"),
		RustFSRegion:       getenv("RUSTFS_REGION"),
		RustFSAccessKey:    getenv("RUSTFS_ACCESS_KEY"),
		RustFSSecretKey:    getenv("RUSTFS_SECRET_KEY"),
		RustFSPathStyle:    getenv("RUSTFS_PATH_STYLE"),
		RustFSReadTimeout:  getenv("RUSTFS_READ_TIMEOUT"),
		RustFSStallTimeout: getenv("RUSTFS_STALL_TIMEOUT"),
	}
}

// checkConfig validates configuration completeness and shape. It is a pure
// function over Config, so tests can exercise it without touching the process
// environment.
func checkConfig(cfg Config) Report {
	var checks []Check

	// required non-secret string
	req := func(key, val string) {
		if strings.TrimSpace(val) == "" {
			checks = append(checks, Check{Key: key, Status: "missing"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	// required secret: presence only, value never stored in the report
	reqSecret := func(key, val string) {
		if val == "" {
			checks = append(checks, Check{Key: key, Status: "missing"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	reqPort := func(key, val string) {
		if strings.TrimSpace(val) == "" {
			checks = append(checks, Check{Key: key, Status: "missing"})
			return
		}
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n < 1 || n > 65535 {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: "port must be an integer in 1..65535"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	reqEndpoint := func(key, val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			checks = append(checks, Check{Key: key, Status: "missing"})
			return
		}
		u, err := url.Parse(v)
		if err != nil || u.Scheme == "" || u.Host == "" {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: "endpoint must be a URL with scheme and host"})
			return
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: "endpoint scheme must be http or https"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	reqBucket := func(key, val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			checks = append(checks, Check{Key: key, Status: "missing"})
			return
		}
		if err := validateBucketName(v); err != nil {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: err.Error()})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	optBool := func(key, val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			checks = append(checks, Check{Key: key, Status: "ok"}) // optional, unset is fine
			return
		}
		if _, err := strconv.ParseBool(v); err != nil {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: "must be a boolean (true/false/1/0)"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}
	optDuration := func(key, val string) {
		v := strings.TrimSpace(val)
		if v == "" {
			checks = append(checks, Check{Key: key, Status: "ok"}) // optional, unset is fine
			return
		}
		if parseDuration(v) == 0 {
			checks = append(checks, Check{Key: key, Status: "invalid", Detail: "must be a duration (e.g. 30s) or seconds"})
			return
		}
		checks = append(checks, Check{Key: key, Status: "ok"})
	}

	// MySQL isolation
	req("DB_HOST", cfg.DBHost)
	reqPort("DB_PORT", cfg.DBPort)
	req("DB_USER", cfg.DBUser)
	reqSecret("DB_PASSWORD", cfg.DBPassword)
	req("DB_NAME", cfg.DBName)

	// Valkey isolation
	req("VALKEY_HOST", cfg.ValkeyHost)
	reqPort("VALKEY_PORT", cfg.ValkeyPort)

	// RustFS minimal-permission access
	reqEndpoint("RUSTFS_ENDPOINT", cfg.RustFSEndpoint)
	reqBucket("RUSTFS_BUCKET", cfg.RustFSBucket)
	req("RUSTFS_REGION", cfg.RustFSRegion)
	reqSecret("RUSTFS_ACCESS_KEY", cfg.RustFSAccessKey)
	reqSecret("RUSTFS_SECRET_KEY", cfg.RustFSSecretKey)
	optBool("RUSTFS_PATH_STYLE", cfg.RustFSPathStyle)
	optDuration("RUSTFS_READ_TIMEOUT", cfg.RustFSReadTimeout)
	optDuration("RUSTFS_STALL_TIMEOUT", cfg.RustFSStallTimeout)

	ok := true
	for _, c := range checks {
		if c.Status != "ok" {
			ok = false
			break
		}
	}
	return Report{OK: ok, Checks: checks}
}

// validateBucketName enforces S3/RustFS-compatible bucket naming: 3..63 chars,
// lowercase letters/digits/hyphens/dots, no leading/trailing hyphen or dot, no
// two adjacent dots, and not IP-shaped. This is where the compatibility of the
// originally proposed "maccmsGolang_dev" (uppercase + underscore) is rejected
// in favour of the candidate "maccmsgolang-dev".
func validateBucketName(name string) error {
	if len(name) < 3 || len(name) > 63 {
		return fmt.Errorf("bucket name length must be 3..63 (got %d)", len(name))
	}
	if name != strings.ToLower(name) {
		return fmt.Errorf("bucket name must be lowercase")
	}
	if strings.Contains(name, "_") {
		return fmt.Errorf("bucket name must not contain underscores")
	}
	first, last := name[0], name[len(name)-1]
	if !isLowerAlnum(first) || !isLowerAlnum(last) {
		return fmt.Errorf("bucket name must start and end with a lowercase letter or digit")
	}
	if net.ParseIP(name) != nil {
		return fmt.Errorf("bucket name must not look like an IP address")
	}
	prevDot := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			prevDot = false
		case c == '-':
			prevDot = false
		case c == '.':
			if prevDot {
				return fmt.Errorf("bucket name must not contain two adjacent dots")
			}
			prevDot = true
		default:
			return fmt.Errorf("bucket name contains an invalid character")
		}
	}
	return nil
}

func isLowerAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// parseDuration accepts a Go duration (e.g. "30s") or a bare number of
// seconds. It returns 0 for unparseable input.
func parseDuration(v string) time.Duration {
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 0
}

// renderJSON serialises the report. The report contains only key names and
// verdicts, never values or secrets.
func renderJSON(rep Report) string {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Sprintf(`{"ok":false,"error":%q}`+"\n", err.Error())
	}
	return string(b)
}

// renderText produces a human-readable report listing key names and verdicts
// only. Secret values are never rendered.
func renderText(rep Report) string {
	var b strings.Builder
	b.WriteString("pre-check: MySQL/Valkey isolation + RustFS minimal-permission access (config only)\n")
	missing, invalid := 0, 0
	for _, c := range rep.Checks {
		mark := map[string]string{"ok": "ok     ", "missing": "MISSING", "invalid": "INVALID"}[c.Status]
		if mark == "" {
			mark = c.Status
		}
		line := fmt.Sprintf("  [%-7s] %s", mark, c.Key)
		if c.Detail != "" {
			line += " (" + c.Detail + ")"
		}
		b.WriteString(line + "\n")
		if c.Status == "missing" {
			missing++
		}
		if c.Status == "invalid" {
			invalid++
		}
	}
	if rep.OK {
		b.WriteString("result: PASS — all required keys present and valid\n")
		b.WriteString("note: no connection attempted, no bucket created, no credential value read or printed\n")
	} else {
		b.WriteString(fmt.Sprintf("result: REFUSE TO RUN — %d missing, %d invalid\n", missing, invalid))
		b.WriteString("note: fix the listed keys (names only) before starting any test; nothing was dialed\n")
	}
	return b.String()
}
