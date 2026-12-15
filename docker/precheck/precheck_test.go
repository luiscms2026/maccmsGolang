package main

import (
	"strings"
	"testing"
)

func validConfig() Config {
	return Config{
		DBHost:     "mysql",
		DBPort:     "3306",
		DBUser:     "synthetic-user",
		DBPassword: "synthetic-password",
		DBName:     "synthetic_db",

		ValkeyHost: "valkey",
		ValkeyPort: "6379",

		RustFSEndpoint:     "http://rustfs:9000",
		RustFSBucket:       "maccmsgolang-dev",
		RustFSRegion:       "us-east-1",
		RustFSAccessKey:    "synthetic-access-key",
		RustFSSecretKey:    "synthetic-secret-key",
		RustFSPathStyle:    "true",
		RustFSReadTimeout:  "30s",
		RustFSStallTimeout: "15s",
	}
}

func TestAllPresentValid(t *testing.T) {
	rep := checkConfig(validConfig())
	if !rep.OK {
		t.Fatalf("expected OK, got non-OK report: %v", rep.Checks)
	}
	for _, c := range rep.Checks {
		if c.Status != "ok" {
			t.Errorf("check %s: expected status ok, got %s", c.Key, c.Status)
		}
	}
}

func TestMissingConfigRefusesToRun(t *testing.T) {
	cfg := validConfig()
	cfg.DBPassword = "" // required secret missing
	rep := checkConfig(cfg)
	if rep.OK {
		t.Fatal("expected refusal when a required key is missing")
	}
	assertCheck(t, rep, "DB_PASSWORD", "missing")
}

func TestMissingAllConfigRefusesToRun(t *testing.T) {
	rep := checkConfig(Config{})
	if rep.OK {
		t.Fatal("expected refusal with an empty config")
	}
	// every required key must be reported missing
	missing := map[string]bool{}
	for _, c := range rep.Checks {
		if c.Status == "missing" {
			missing[c.Key] = true
		}
	}
	for _, k := range []string{
		"DB_HOST", "DB_PORT", "DB_USER", "DB_PASSWORD", "DB_NAME",
		"VALKEY_HOST", "VALKEY_PORT",
		"RUSTFS_ENDPOINT", "RUSTFS_BUCKET", "RUSTFS_REGION",
		"RUSTFS_ACCESS_KEY", "RUSTFS_SECRET_KEY",
	} {
		if !missing[k] {
			t.Errorf("expected %s to be reported missing", k)
		}
	}
}

func TestInvalidPortRefusesToRun(t *testing.T) {
	for _, bad := range []string{"0", "65536", "notaport", "-1"} {
		cfg := validConfig()
		cfg.DBPort = bad
		rep := checkConfig(cfg)
		if rep.OK {
			t.Errorf("DB_PORT=%q: expected refusal", bad)
			continue
		}
		assertCheck(t, rep, "DB_PORT", "invalid")
	}
}

func TestBucketNamingCompatibility(t *testing.T) {
	// The originally proposed name is rejected; the candidate is accepted.
	cfg := validConfig()
	cfg.RustFSBucket = "maccmsGolang_dev"
	rep := checkConfig(cfg)
	if rep.OK {
		t.Fatal("expected 'maccmsGolang_dev' (uppercase + underscore) to be rejected")
	}
	assertCheck(t, rep, "RUSTFS_BUCKET", "invalid")

	cfg = validConfig()
	cfg.RustFSBucket = "maccmsgolang-dev"
	rep = checkConfig(cfg)
	if !rep.OK {
		t.Fatalf("expected 'maccmsgolang-dev' to be accepted: %v", rep.Checks)
	}
}

func TestBucketNameEdgeCases(t *testing.T) {
	cases := map[string]bool{
		"ab":                false, // too short
		"192.168.0.1":       false, // IP-shaped
		"-leading":          false, // leading hyphen
		"trailing-":         false, // trailing hyphen
		".leading":          false, // leading dot
		"trailing.":         false, // trailing dot
		"two..dots":         false, // adjacent dots
		"has_underscore":    false, // underscore
		"UpperCased":        false, // uppercase
		"a":                 false, // too short
		"valid-bucket-name": true,
		"a.b.c":             true,
		"abc123":            true,
	}
	for name, wantValid := range cases {
		cfg := validConfig()
		cfg.RustFSBucket = name
		rep := checkConfig(cfg)
		gotValid := rep.OK
		if gotValid != wantValid {
			t.Errorf("bucket %q: got OK=%v, want %v", name, gotValid, wantValid)
		}
	}
}

func TestEndpointShapeWithoutDial(t *testing.T) {
	// Parsing only — this test must never attempt a connection.
	valid := []string{"http://rustfs:9000", "https://s3.example.internal", "http://127.0.0.1:9000"}
	for _, e := range valid {
		cfg := validConfig()
		cfg.RustFSEndpoint = e
		if rep := checkConfig(cfg); !rep.OK {
			t.Errorf("endpoint %q: expected OK, got %v", e, rep.Checks)
		}
	}
	invalid := []string{"", "rustfs:9000", "ftp://rustfs:9000", "://missing", "http://"}
	for _, e := range invalid {
		cfg := validConfig()
		cfg.RustFSEndpoint = e
		rep := checkConfig(cfg)
		if rep.OK {
			t.Errorf("endpoint %q: expected refusal", e)
			continue
		}
		if e == "" {
			assertCheck(t, rep, "RUSTFS_ENDPOINT", "missing")
		} else {
			assertCheck(t, rep, "RUSTFS_ENDPOINT", "invalid")
		}
	}
}

func TestSecretsNeverRendered(t *testing.T) {
	cfg := validConfig()
	const marker = "S3CR3T-DO-NOT-LEAK-918273"
	cfg.DBPassword = "db-" + marker
	cfg.RustFSAccessKey = "ak-" + marker
	cfg.RustFSSecretKey = "sk-" + marker

	rep := checkConfig(cfg)
	for _, out := range []string{renderText(rep), renderJSON(rep)} {
		if strings.Contains(out, marker) {
			t.Fatalf("secret value leaked into output:\n%s", out)
		}
	}
}

func TestOptionalFields(t *testing.T) {
	cfg := validConfig()
	cfg.RustFSPathStyle = ""
	cfg.RustFSReadTimeout = ""
	cfg.RustFSStallTimeout = ""
	rep := checkConfig(cfg)
	if !rep.OK {
		t.Fatalf("optional fields unset should still pass: %v", rep.Checks)
	}

	cfg = validConfig()
	cfg.RustFSPathStyle = "notabool"
	rep = checkConfig(cfg)
	if rep.OK {
		t.Fatal("expected invalid bool to refuse")
	}
	assertCheck(t, rep, "RUSTFS_PATH_STYLE", "invalid")

	cfg = validConfig()
	cfg.RustFSReadTimeout = "soon"
	rep = checkConfig(cfg)
	if rep.OK {
		t.Fatal("expected invalid duration to refuse")
	}
	assertCheck(t, rep, "RUSTFS_READ_TIMEOUT", "invalid")
}

func TestDurationParsing(t *testing.T) {
	cases := map[string]bool{
		"30s":  true,
		"1m":   true,
		"120":  true, // bare seconds
		"0":    false,
		"soon": false,
	}
	for v, want := range cases {
		got := parseDuration(v) != 0
		if got != want {
			t.Errorf("parseDuration(%q)=%v, want %v", v, got, want)
		}
	}
}

func assertCheck(t *testing.T, rep Report, key, status string) {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Key == key {
			if c.Status != status {
				t.Errorf("check %s: expected status %s, got %s", key, status, c.Status)
			}
			return
		}
	}
	t.Errorf("check %s: not found in report", key)
}
