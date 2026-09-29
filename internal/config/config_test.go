// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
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

// TestValidateAcceptsTheExampleFilesOwnWebhookBlock confirms the documented webhook: block
// (config.example.yaml, commented out by default) is itself well-formed and Validate-passing once
// uncommented and its own CHANGE_ME placeholder is replaced -- not just that the file parses, but
// that the shape this file actually documents for an operator to copy really works. Checked with
// validateWebhook alone, not the full Validate: render.token's own placeholder (still present,
// unrelated to this block) would fail that regardless, which is TestValidateRefusesThe
// ExampleFileVerbatim's own job, not this test's.
func TestValidateAcceptsTheExampleFilesOwnWebhookBlock(t *testing.T) {
	data, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatalf("read config.example.yaml: %v", err)
	}
	cfg, err := Load(writeConfig(t, string(data)))
	if err != nil {
		t.Fatalf("Load(config.example.yaml): %v", err)
	}
	cfg.Webhook = WebhookConfig{
		URL: "https://hooks.example.com/services/T00/B00/XXXXXXXX", Secret: "s3cr3t-webhook-key", Timeout: "5s",
	}
	if err := cfg.validateWebhook(); err != nil {
		t.Errorf("validateWebhook with the example file's own documented webhook shape = %v, want nil", err)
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

// TestValidateRefusesMasterKeyInsideAnyDataRoot is docs/security.md section 7.3's "a chave mestra
// não pode estar no mesmo backup que os dados," enforced at boot: internal/store/backup.go's own
// excludeMasterKey only ever protects the artefact `peart backup` itself produces, never a
// filesystem-level backup (tar, a volume snapshot, rsync) of the configured data directories
// themselves. Each case below asserts the error names the field it conflicts with, not merely that
// Validate returned non-nil -- a check that only tested for "some error" would still pass against an
// empty implementation of validateMasterKeyLocation, since every case here also fails
// TestValidateRequiredFields' own required-field loop for unrelated reasons if that loop runs first.
func TestValidateRefusesMasterKeyInsideAnyDataRoot(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*Config)
		wantErr     bool
		wantContain string // required whenever wantErr is true
	}{
		{
			name:    "key outside every root",
			mutate:  func(c *Config) { c.MasterKeyPath = "/etc/peart/master.key" },
			wantErr: false,
		},
		{
			name: "key equals db_path's own directory",
			mutate: func(c *Config) {
				c.DBPath = "/var/lib/peart/db/peart.db"
				c.MasterKeyPath = "/var/lib/peart/db"
			},
			wantErr:     true,
			wantContain: "db_path",
		},
		{
			name: "key inside evidence_root",
			mutate: func(c *Config) {
				c.EvidenceRoot = "/var/lib/peart/evidence"
				c.MasterKeyPath = "/var/lib/peart/evidence/master.key"
			},
			wantErr:     true,
			wantContain: "evidence_root",
		},
		{
			name: "key in a deep subdirectory of report_root",
			mutate: func(c *Config) {
				c.ReportRoot = "/var/lib/peart/reports"
				c.MasterKeyPath = "/var/lib/peart/reports/a/b/c/master.key"
			},
			wantErr:     true,
			wantContain: "report_root",
		},
		{
			name: "sibling directory sharing a name prefix with a root is not contained",
			mutate: func(c *Config) {
				c.DBPath = "/var/lib/peart/db/peart.db"
				c.MasterKeyPath = "/var/lib/peart/db-backup/master.key"
			},
			wantErr: false,
		},
		{
			name: "key inside render.work_root",
			mutate: func(c *Config) {
				c.Render.WorkRoot = "/var/lib/peart/work"
				c.MasterKeyPath = "/var/lib/peart/work/master.key"
			},
			wantErr:     true,
			wantContain: "render.work_root",
		},
		{
			name: "relative root, absolute key, still contained",
			mutate: func(c *Config) {
				c.LogoRoot = "testdata-logos"
				abs, err := filepath.Abs("testdata-logos/master.key")
				if err != nil {
					t.Fatalf("filepath.Abs: %v", err)
				}
				c.MasterKeyPath = abs
			},
			wantErr:     true,
			wantContain: "logo_root",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, validYAML))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.mutate(&cfg)

			err = cfg.Validate()
			if !tt.wantErr {
				if err != nil {
					t.Errorf("Validate: %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Validate: want an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantContain) {
				t.Errorf("Validate error %q does not name the conflicting field %q", err.Error(), tt.wantContain)
			}
		})
	}
}

// TestValidateMasterKeyEmptyStillReportsRequired is the ordering guarantee validateMasterKeyLocation's
// own call site depends on: it runs after the required-field loop in validateCommon specifically so
// an empty master_key_path keeps producing "master_key_path is required" instead of the new,
// unrelated location error (an empty string resolves to the working directory via filepath.Abs,
// which would otherwise be a false containment match against nearly anything).
func TestValidateMasterKeyEmptyStillReportsRequired(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.MasterKeyPath = ""

	err = cfg.Validate()
	if err == nil {
		t.Fatal("Validate: want an error for empty master_key_path, got nil")
	}
	if !strings.Contains(err.Error(), "master_key_path is required") {
		t.Errorf("Validate error = %q, want it to still read \"master_key_path is required\"", err.Error())
	}
}

// TestValidatePortalAppliesSameMasterKeyRule proves ValidatePortal shares validateCommon's own
// master-key-location check, including the render.work_root exception validateMasterKeyLocation's
// own doc comment calls out: ValidatePortal never reads the rest of cfg.Render, but the work_root
// value is still loaded and still checked, because the sidecar work directory is a risk for both
// surfaces regardless of which one actually renders through it.
func TestValidatePortalAppliesSameMasterKeyRule(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.EvidenceRoot = "/var/lib/peart/evidence"
	cfg.MasterKeyPath = "/var/lib/peart/evidence/master.key"

	if err := cfg.ValidatePortal(); err == nil {
		t.Fatal("ValidatePortal: want an error for a master_key_path inside evidence_root, got nil")
	} else if !strings.Contains(err.Error(), "evidence_root") {
		t.Errorf("ValidatePortal error %q does not name evidence_root", err.Error())
	}

	cfg.Render.WorkRoot = "/var/lib/peart/work"
	cfg.MasterKeyPath = "/var/lib/peart/work/master.key"
	if err := cfg.ValidatePortal(); err == nil {
		t.Fatal("ValidatePortal: want an error for a master_key_path inside render.work_root, got nil")
	} else if !strings.Contains(err.Error(), "render.work_root") {
		t.Errorf("ValidatePortal error %q does not name render.work_root", err.Error())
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

// TestLoadNormalizesPublicURLTrailingSlash is SurfaceConfig.PublicURL's own required proof for task
// PUBLIC-URL's "sem barra final (normalizar)": a trailing slash, however the operator happened to
// write it, must not survive Load -- every later reader (Validate, EnrollURL) has to see one
// canonical form, or "https://x.example.com" and "https://x.example.com/" would build two different-
// looking links for what is really the same server.
func TestLoadNormalizesPublicURLTrailingSlash(t *testing.T) {
	yamlWithPublicURL := strings.Replace(
		validYAML,
		"internal:\n  listen_addr: \":8080\"\n",
		"internal:\n  listen_addr: \":8080\"\n  public_url: \"https://internal.example.com/\"\n",
		1,
	)
	cfg, err := Load(writeConfig(t, yamlWithPublicURL))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Internal.PublicURL != "https://internal.example.com" {
		t.Errorf("Internal.PublicURL = %q, want the trailing slash stripped", cfg.Internal.PublicURL)
	}
}

// TestValidatePublicURLWhenSet is validatePublicURL's own table-driven proof: empty is always fine
// (task PUBLIC-URL's own "campo opcional"), a well-formed bare origin passes, and every one of the
// malformed shapes the ticket names -- no scheme, wrong scheme, no host, a path, a query, a
// fragment -- is refused at boot rather than only noticed once a link built from it 404s.
func TestValidatePublicURLWhenSet(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"empty is optional", "", false},
		{"well-formed https", "https://internal.example.com", false},
		{"well-formed http", "http://internal.example.com", false},
		{"well-formed with port", "https://internal.example.com:8443", false},
		{"no scheme", "internal.example.com", true},
		{"unsupported scheme", "ftp://internal.example.com", true},
		{"no host", "https://", true},
		{"has a path", "https://internal.example.com/enroll.html", true},
		{"has a query", "https://internal.example.com?x=1", true},
		{"has a fragment", "https://internal.example.com#x", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePublicURL("internal.public_url", tt.value, false)
			if tt.wantErr && err == nil {
				t.Errorf("validatePublicURL(%q) = nil, want an error", tt.value)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validatePublicURL(%q) = %v, want nil", tt.value, err)
			}
		})
	}
}

// TestValidatePublicURLRequiresHTTPSWhenTLSIsTrue is the coherence rule task PUBLIC-URL asks for: a
// deployment that terminates TLS in front of PEART (tls: true) handing out an http:// enrollment
// link in every invitation would be wrong, silently, until someone actually clicked one -- refused
// at boot instead, the same "negação por padrão verificada na inicialização" every other check in
// this file already follows.
func TestValidatePublicURLRequiresHTTPSWhenTLSIsTrue(t *testing.T) {
	if err := validatePublicURL("internal.public_url", "http://internal.example.com", true); err == nil {
		t.Error("validatePublicURL(http, requireHTTPS=true) = nil, want an error")
	}
	if err := validatePublicURL("internal.public_url", "https://internal.example.com", true); err != nil {
		t.Errorf("validatePublicURL(https, requireHTTPS=true) = %v, want nil", err)
	}
	if err := validatePublicURL("internal.public_url", "http://internal.example.com", false); err != nil {
		t.Errorf("validatePublicURL(http, requireHTTPS=false) = %v, want nil: tls is not on", err)
	}
}

// TestValidateChecksBothSurfacesPublicURL proves internal.public_url and portal.public_url are each
// actually reached by Validate, not merely by the standalone validatePublicURL tests above: a
// malformed value on either surface must refuse the whole config, the same as any other field
// Validate already checks.
func TestValidateChecksBothSurfacesPublicURL(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"internal.public_url", func(c *Config) { c.Internal.PublicURL = "not-a-url" }},
		{"portal.public_url", func(c *Config) { c.Portal.PublicURL = "not-a-url" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, validYAML))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate: want an error for a malformed %s, got nil", tt.name)
			}
		})
	}
}

// TestEnrollURL is SurfaceConfig.EnrollURL's own required proof: a real link built from PublicURL
// when it is set, and an explicit "cannot build one" (ok=false, empty string) when it is not --
// never a guessed host standing in for the missing value.
func TestEnrollURL(t *testing.T) {
	set := SurfaceConfig{PublicURL: "https://internal.example.com"}
	gotURL, ok := set.EnrollURL("abc123")
	if !ok {
		t.Fatal("EnrollURL: ok = false, want true when PublicURL is set")
	}
	if want := "https://internal.example.com/enroll.html?token=abc123"; gotURL != want {
		t.Errorf("EnrollURL = %q, want %q", gotURL, want)
	}

	unset := SurfaceConfig{}
	gotURL, ok = unset.EnrollURL("abc123")
	if ok || gotURL != "" {
		t.Errorf("EnrollURL (unset PublicURL) = (%q, %v), want (\"\", false)", gotURL, ok)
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

// ---------------------------------------------------------------------------------------------
// NotifySeverities (task NOTIFICATIONS-1)
// ---------------------------------------------------------------------------------------------

func TestNotifySeveritiesDefaultsWhenEmpty(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got, err := cfg.NotifySeverities()
	if err != nil {
		t.Fatalf("NotifySeverities: %v", err)
	}
	want := []domain.Severity{domain.SeverityCritical, domain.SeverityHigh}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("NotifySeverities() = %v, want the default %v", got, want)
	}
}

// TestNotifySeveritiesHonorsConfiguredList is the ticket's own required proof: a custom list
// (including medium, which the default omits) changes what NotifySeverities resolves to.
func TestNotifySeveritiesHonorsConfiguredList(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Notification.Severities = []string{"medium", "high"}

	got, err := cfg.NotifySeverities()
	if err != nil {
		t.Fatalf("NotifySeverities: %v", err)
	}
	want := []domain.Severity{domain.SeverityMedium, domain.SeverityHigh}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("NotifySeverities() = %v, want the configured %v", got, want)
	}
}

func TestNotifySeveritiesRejectsAnInvalidValue(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Notification.Severities = []string{"critcal"}

	if _, err := cfg.NotifySeverities(); err == nil {
		t.Fatal("NotifySeverities with a typo'd severity = nil error, want a validation failure")
	}
}

// TestValidateRejectsAnInvalidNotifySeverity proves Validate itself, not only NotifySeverities in
// isolation, refuses a misconfigured severity at boot -- the same discipline validateCommon
// already gives SessionTimeouts.
func TestValidateRejectsAnInvalidNotifySeverity(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Notification.Severities = []string{"urgent"}

	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with a misconfigured notification severity = nil error, want a validation failure")
	}
}

// ---------------------------------------------------------------------------------------------
// Webhook (task NOTIFICATIONS-3)
// ---------------------------------------------------------------------------------------------

// TestValidateAcceptsUnconfiguredWebhook is WebhookConfig's own required "off by default": validYAML
// carries no webhook block at all, and Validate must not refuse a config that simply never opted in.
func TestValidateAcceptsUnconfiguredWebhook(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate with no webhook block = %v, want nil", err)
	}
}

func TestValidateAcceptsConfiguredWebhook(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{
		URL: "https://hooks.example.com/services/T0/B0/XXX", Secret: "s3cr3t-webhook-key", Timeout: "10s",
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate with a fully configured webhook = %v, want nil", err)
	}
}

func TestValidateRefusesWebhookURLWithoutSecret(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{URL: "https://hooks.example.com/services/T0/B0/XXX"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with webhook.url set and no secret = nil error, want a validation failure")
	}
}

func TestValidateRefusesMalformedWebhookURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"no scheme", "hooks.example.com/services/T0"},
		{"ftp scheme", "ftp://hooks.example.com/services/T0"},
		{"no host", "https:///services/T0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(writeConfig(t, validYAML))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			cfg.Webhook = WebhookConfig{URL: tt.url, Secret: "s3cr3t-webhook-key"}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate with webhook.url %q = nil error, want a validation failure", tt.url)
			}
		})
	}
}

// TestValidateRefusesWebhookURLPlainHTTPWhenTLSIsTrue mirrors
// TestValidatePublicURLRequiresHTTPSWhenTLSIsTrue: validYAML sets tls: true, so an outbound webhook
// endpoint carrying the shared secret over plain HTTP is refused at boot the same way a plain-HTTP
// public_url already is.
func TestValidateRefusesWebhookURLPlainHTTPWhenTLSIsTrue(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{URL: "http://hooks.example.com/services/T0", Secret: "s3cr3t-webhook-key"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with an http:// webhook.url and tls: true = nil error, want a validation failure")
	}
}

func TestValidateRefusesMalformedWebhookTimeout(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{
		URL: "https://hooks.example.com/services/T0", Secret: "s3cr3t-webhook-key", Timeout: "not-a-duration",
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate with a malformed webhook.timeout = nil error, want a validation failure")
	}
}

// TestValidatePortalIgnoresWebhookBlock mirrors TestValidatePortalIgnoresRenderBlock: the portal
// never publishes a finding or releases a report, so it never dispatches this webhook, and must
// never refuse to start over a block -- even a badly misconfigured one -- it will never read.
func TestValidatePortalIgnoresWebhookBlock(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{URL: "https://hooks.example.com/services/T0"} // no secret: refused by Validate, above
	if err := cfg.ValidatePortal(); err != nil {
		t.Errorf("ValidatePortal with a misconfigured webhook block = %v, want nil", err)
	}
}

func TestWebhookTimeoutDefaultsWhenEmpty(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got, err := cfg.WebhookTimeout()
	if err != nil {
		t.Fatalf("WebhookTimeout: %v", err)
	}
	if got != DefaultWebhookTimeout {
		t.Errorf("WebhookTimeout() = %v, want the default %v", got, DefaultWebhookTimeout)
	}
}

func TestWebhookTimeoutHonorsConfiguredValue(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook.Timeout = "3s"
	got, err := cfg.WebhookTimeout()
	if err != nil {
		t.Fatalf("WebhookTimeout: %v", err)
	}
	if got != 3*time.Second {
		t.Errorf("WebhookTimeout() = %v, want 3s", got)
	}
}

func TestWebhookTimeoutRejectsNonPositiveValue(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook.Timeout = "0s"
	if _, err := cfg.WebhookTimeout(); err == nil {
		t.Fatal("WebhookTimeout with 0s = nil error, want a validation failure")
	}
}

// TestMaskedRedactsWebhookSecret is TestMaskedRedactsTheSecretAndNothingElse's own required
// extension for task NOTIFICATIONS-3: webhook.secret is exactly the kind of credential
// render.token already is, and must never survive into a dumped or logged config.
func TestMaskedRedactsWebhookSecret(t *testing.T) {
	cfg, err := Load(writeConfig(t, validYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Webhook = WebhookConfig{URL: "https://hooks.example.com/services/T0", Secret: "s3cr3t-webhook-key", Timeout: "10s"}

	masked := cfg.Masked()

	data, err := yaml.Marshal(masked)
	if err != nil {
		t.Fatalf("marshal masked config: %v", err)
	}
	if bytes.Contains(data, []byte(cfg.Webhook.Secret)) {
		t.Errorf("masked output contains the real webhook secret:\n%s", data)
	}
	if !bytes.Contains(data, []byte(cfg.Webhook.URL)) {
		t.Errorf("masked output lost non-sensitive webhook.url:\n%s", data)
	}
	if cfg.Webhook.Secret != "s3cr3t-webhook-key" {
		t.Error("Masked mutated the original Config's own Webhook.Secret")
	}
}
