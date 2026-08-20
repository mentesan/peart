package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"gopkg.in/yaml.v3"
)

// validYAML is a complete, Validate-passing configuration, the baseline every test below mutates
// one field of at a time.
const validYAML = `
db_path: /var/lib/peart/db/peart.db
master_key_path: /etc/peart/master.key
evidence_root: /var/lib/peart/evidence
rendition_root: /var/lib/peart/renditions
report_root: /var/lib/peart/reports
logo_root: /var/lib/peart/logos
avatar_root: /var/lib/peart/avatars
installation_root: /var/lib/peart/installation
internal:
  listen_addr: ":8080"
portal:
  listen_addr: ":8081"
tls: true
accept_insecure_http: false
render:
  base_url: "http://127.0.0.1:8090"
  token: "s3cr3t-render-token-do-not-print-me"
  work_root: /var/lib/peart/work
  timeout: 60s
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestLoadValidConfig(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DBPath != "/var/lib/peart/db/peart.db" {
		t.Errorf("DBPath = %q", cfg.DBPath)
	}
	if cfg.Render.Token != "s3cr3t-render-token-do-not-print-me" {
		t.Errorf("Render.Token = %q", cfg.Render.Token)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
		t.Fatal("Load: want an error for a missing file, got nil")
	}
}

func TestLoadRefusesUnknownField(t *testing.T) {
	if _, err := Load(writeConfig(t, validYAML+"\nunknown_field: 1\n")); err == nil {
		t.Fatal("Load: want an error for an unknown field, got nil")
	}
}

func TestLoadRefusesMalformedYAML(t *testing.T) {
	if _, err := Load(writeConfig(t, "db_path: [unterminated")); err == nil {
		t.Fatal("Load: want an error for malformed YAML, got nil")
	}
}

// TestValidateRefusesInsecureHTTPWithoutExplicitAcceptance is docs/security.md section 11's own
// requirement: the service refuses to run over plain HTTP without an explicit risk acceptance
// flag. tls: false alone must be refused; tls: false with accept_insecure_http: true must pass.
func TestValidateRefusesInsecureHTTPWithoutExplicitAcceptance(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	cfg.TLS = false
	cfg.AcceptInsecureHTTP = false
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate: want an error for tls: false with no explicit acceptance, got nil")
	}

	cfg.AcceptInsecureHTTP = true
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate: %v, want tls: false to be accepted once accept_insecure_http is true", err)
	}
}

// TestValidateRefusesTheExampleFileVerbatim is the "sem credencial padrão" half of docs/security.md
// section 11, made concrete: config.example.yaml, loaded and validated exactly as shipped, must
// fail, because its render.token is still the placeholder no real deployment should run with.
func TestValidateRefusesTheExampleFileVerbatim(t *testing.T) {
	data, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatalf("read config.example.yaml: %v", err)
	}
	cfg, err := Load(writeConfig(t, string(data)))
	if err != nil {
		t.Fatalf("Load(config.example.yaml): %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate(config.example.yaml): want an error (the example's own placeholder token), got nil")
	}
}

func TestValidateRequiredFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"db_path", func(c *Config) { c.DBPath = "" }},
		{"master_key_path", func(c *Config) { c.MasterKeyPath = "" }},
		{"evidence_root", func(c *Config) { c.EvidenceRoot = "" }},
		{"rendition_root", func(c *Config) { c.RenditionRoot = "" }},
		{"report_root", func(c *Config) { c.ReportRoot = "" }},
		{"logo_root", func(c *Config) { c.LogoRoot = "" }},
		{"avatar_root", func(c *Config) { c.AvatarRoot = "" }},
		{"installation_root", func(c *Config) { c.InstallationRoot = "" }},
		{"internal.listen_addr", func(c *Config) { c.Internal.ListenAddr = "" }},
		{"portal.listen_addr", func(c *Config) { c.Portal.ListenAddr = "" }},
		{"render.base_url", func(c *Config) { c.Render.BaseURL = "" }},
		{"render.work_root", func(c *Config) { c.Render.WorkRoot = "" }},
		{"render.token empty", func(c *Config) { c.Render.Token = "" }},
		{"render.token placeholder", func(c *Config) { c.Render.Token = insecurePlaceholder }},
		{"render.timeout empty", func(c *Config) { c.Render.Timeout = "" }},
		{"render.timeout malformed", func(c *Config) { c.Render.Timeout = "not-a-duration" }},
		{"render.timeout zero", func(c *Config) { c.Render.Timeout = "0s" }},
		{"render.timeout negative", func(c *Config) { c.Render.Timeout = "-1s" }},
		{"session.inactivity_timeout malformed", func(c *Config) { c.Session.InactivityTimeout = "not-a-duration" }},
		{"session.inactivity_timeout zero", func(c *Config) { c.Session.InactivityTimeout = "0s" }},
		{"session.inactivity_timeout negative", func(c *Config) { c.Session.InactivityTimeout = "-1h" }},
		{"session.inactivity_timeout exceeds max", func(c *Config) { c.Session.InactivityTimeout = "5h" }},
		{"session.absolute_timeout malformed", func(c *Config) { c.Session.AbsoluteTimeout = "not-a-duration" }},
		{"session.absolute_timeout zero", func(c *Config) { c.Session.AbsoluteTimeout = "0s" }},
		{"session.absolute_timeout negative", func(c *Config) { c.Session.AbsoluteTimeout = "-1h" }},
		{"session.absolute_timeout shorter than inactivity", func(c *Config) {
			c.Session.InactivityTimeout = "2h"
			c.Session.AbsoluteTimeout = "1h"
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, validYAML))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate: want an error for %s, got nil", tt.name)
			}
		})
	}
}

// TestSessionTimeoutsDefaultsToAuthDefaultTimeouts is docs/security.md section 3.3's "ambos
// configuráveis" met without forcing every operator to name a value: validYAML carries no session
// block at all, so both fields resolve to auth.DefaultTimeouts' own values.
func TestSessionTimeoutsDefaultsToAuthDefaultTimeouts(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got, err := cfg.SessionTimeouts()
	if err != nil {
		t.Fatalf("SessionTimeouts: %v", err)
	}
	if got != auth.DefaultTimeouts {
		t.Errorf("SessionTimeouts() = %+v, want auth.DefaultTimeouts %+v", got, auth.DefaultTimeouts)
	}
}

// TestSessionTimeoutsHonorsConfiguredValues is the user-facing half of the same requirement: an
// operator naming both fields gets exactly those values back, up to auth.MaxInactivityTimeout.
func TestSessionTimeoutsHonorsConfiguredValues(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Session.InactivityTimeout = "3h"
	cfg.Session.AbsoluteTimeout = "24h"

	got, err := cfg.SessionTimeouts()
	if err != nil {
		t.Fatalf("SessionTimeouts: %v", err)
	}
	want := auth.Timeouts{Inactivity: 3 * time.Hour, Absolute: 24 * time.Hour}
	if got != want {
		t.Errorf("SessionTimeouts() = %+v, want %+v", got, want)
	}
}

// TestSessionTimeoutsAcceptsTheMaxInactivityTimeoutExactly is the boundary case for the "exceeds
// max" refusal above: the ceiling itself must still be accepted, only what is strictly greater.
func TestSessionTimeoutsAcceptsTheMaxInactivityTimeoutExactly(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Session.InactivityTimeout = auth.MaxInactivityTimeout.String()
	if _, err := cfg.SessionTimeouts(); err != nil {
		t.Errorf("SessionTimeouts() with inactivity_timeout at exactly the max = %v, want nil", err)
	}
}

// TestValidatePortalIgnoresRenderBlock is the fix for a real deployment-blocking bug: cmd/peart-
// portal never reads cfg.Render at all (cmd/peart-portal/serve.go's own cmdServe doc comment), and
// compose.yaml only injects PEART_RENDER_TOKEN into the peart and peart-render services, never
// peart-portal. Validate() alone made every portal boot fail against an otherwise-correct config
// carrying the example file's own unedited render.token placeholder. ValidatePortal must accept
// exactly that shape, while still catching every other required field this process does depend on.
func TestValidatePortalIgnoresRenderBlock(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Render = RenderConfig{}
	if err := cfg.ValidatePortal(); err != nil {
		t.Errorf("ValidatePortal with an entirely empty render block = %v, want nil", err)
	}

	cfg.Render.Token = insecurePlaceholder
	if err := cfg.ValidatePortal(); err != nil {
		t.Errorf("ValidatePortal with the placeholder render.token = %v, want nil", err)
	}
}

func TestValidatePortalStillRequiresNonRenderFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"db_path", func(c *Config) { c.DBPath = "" }},
		{"master_key_path", func(c *Config) { c.MasterKeyPath = "" }},
		{"evidence_root", func(c *Config) { c.EvidenceRoot = "" }},
		{"rendition_root", func(c *Config) { c.RenditionRoot = "" }},
		{"report_root", func(c *Config) { c.ReportRoot = "" }},
		{"logo_root", func(c *Config) { c.LogoRoot = "" }},
		{"avatar_root", func(c *Config) { c.AvatarRoot = "" }},
		{"installation_root", func(c *Config) { c.InstallationRoot = "" }},
		{"internal.listen_addr", func(c *Config) { c.Internal.ListenAddr = "" }},
		{"portal.listen_addr", func(c *Config) { c.Portal.ListenAddr = "" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, validYAML))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.ValidatePortal(); err == nil {
				t.Fatalf("ValidatePortal: want an error for %s, got nil", tt.name)
			}
		})
	}
}

func TestValidatePortalStillRefusesInsecureHTTP(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.TLS = false
	cfg.AcceptInsecureHTTP = false
	if err := cfg.ValidatePortal(); err == nil {
		t.Fatal("ValidatePortal: want an error for tls: false with no explicit acceptance, got nil")
	}
}

// TestMaskedRedactsTheSecretAndNothingElse is this task's own required proof, docs/security.md
// section 11: "o comando que imprime a configuração corrente mascara todo valor sensível. Teste
// isso procurando na saída o valor de cada segredo configurado." Masked's own output is what
// cmd/peart config actually prints; this checks the real secret value is absent from it, and that
// everything else -- paths, addresses, the base URL -- survives untouched, so Masked never becomes
// a lazy blanket redaction that also throws away information an operator needs to diagnose a
// config file.
func TestMaskedRedactsTheSecretAndNothingElse(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	secret := cfg.Render.Token
	if secret == "" {
		t.Fatal("test fixture has no secret configured")
	}

	masked := cfg.Masked()

	data, err := yaml.Marshal(masked)
	if err != nil {
		t.Fatalf("marshal masked config: %v", err)
	}
	if bytes.Contains(data, []byte(secret)) {
		t.Errorf("masked output contains the real secret value:\n%s", data)
	}
	if !bytes.Contains(data, []byte(redacted)) {
		t.Errorf("masked output does not contain the redaction placeholder %q:\n%s", redacted, data)
	}

	// Everything else survives: masking one field must not blank the rest of the document.
	for _, want := range []string{cfg.DBPath, cfg.MasterKeyPath, cfg.Render.BaseURL, cfg.Internal.ListenAddr} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("masked output lost non-sensitive field %q:\n%s", want, data)
		}
	}

	// cfg itself, the caller's own copy, is untouched: Masked must not mutate its receiver.
	if cfg.Render.Token != secret {
		t.Error("Masked mutated the original Config's own Render.Token")
	}
}
