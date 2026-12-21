package config

// RustFS is the isolated S3-compatible object-storage configuration for
// template-package / theme-design artifacts (D16a, bucket maccmsgolangdev).
// It is distinct from the Minio admin-upload bucket: template packages need
// their own bucket so a template package write never shares a namespace with
// an upload.
type RustFS struct {
	Endpoint        string `mapstructure:"endpoint" json:"endpoint" yaml:"endpoint"`
	AccessKeyID     string `mapstructure:"access-key-id" json:"access-key-id" yaml:"access-key-id"`
	AccessKeySecret string `mapstructure:"access-key-secret" json:"access-key-secret" yaml:"access-key-secret"`
	Bucket          string `mapstructure:"bucket" json:"bucket" yaml:"bucket"`
	UseSSL          bool   `mapstructure:"use-ssl" json:"use-ssl" yaml:"use-ssl"`
}

// Enabled reports whether the RustFS object storage is configured (all three
// endpoint + credentials + bucket present).
func (r RustFS) Enabled() bool {
	return r.Endpoint != "" && r.AccessKeyID != "" && r.AccessKeySecret != "" && r.Bucket != ""
}
