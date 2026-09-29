// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"gopkg.in/yaml.v3"
)

// redacted replaces every sensitive field's value in Masked's output. A fixed, unmistakable
// placeholder, not an empty string: an empty value could be misread as "not configured," while
// this can only be read as "configured, value withheld."
const redacted = "REDACTED"

// insecurePlaceholder is the literal value config.example.yaml ships Render.Token with.
// Validate refuses it explicitly, on top of the plain emptiness check: docs/security.md
// section 11's "sem credencial padrão" means the example file must never work unedited, not just
// that an empty field is caught.
const insecurePlaceholder = "CHANGE_ME"

// SurfaceConfig is the one setting specific to each of the two HTTP surfaces PEART runs.
type SurfaceConfig struct {
	ListenAddr string `yaml:"listen_addr"`
	// PublicURL is this surface's own externally reachable address (task PUBLIC-URL): scheme, host
	// and port, e.g. "https://internal.example.com" -- never a path, and never with a trailing
	// slash (Load normalizes one away). It exists so every absolute, user-facing link this surface
	// ever hands out (today: an enrollment link) derives from a real, operator-confirmed address
	// instead of a guess -- cmd/peart/user.go used to print a hardcoded placeholder host precisely
	// because nothing here told it what the real one was. Optional, forward-compatible with a
	// config file from before this field existed: Validate does not require it be set, only that it
	// be well-formed when it is (validatePublicURL) -- the requirement that it actually be set is
	// enforced only at the point a link needs building (EnrollURL), never globally at boot, so a
	// deployment that has never wired this up keeps working exactly as before, just without a link
	// this codebase would otherwise have to invent a host for.
	PublicURL string `yaml:"public_url"`

	// TrustedProxies lists the peers whose forwarded header names the real client: single addresses
	// or CIDR ranges, e.g. ["127.0.0.1", "10.0.0.0/8"]. Empty by default, and empty means exactly
	// today's behaviour -- no header is read and the address used everywhere is the TCP peer's.
	//
	// It describes addresses the operator CONTROLS, not addresses they trust in general. Anything on
	// this list can name any client address it likes, so a peer that is not in fact the terminator
	// hands that power back to the client, which is the defect the resolver exists to avoid.
	//
	// Per surface rather than global, because the terminators differ: the portal typically sits
	// behind a tunnel connector delivering on loopback, the internal surface behind a local proxy,
	// and the two can send different headers from different addresses.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// TrustedProxyHeader is the header to read the client address from, and it is configured rather
	// than guessed: a Cloudflare tunnel sends CF-Connecting-IP, an nginx sends whatever it was told
	// to, and assuming X-Forwarded-For would be picking one deployment's answer for every
	// deployment. Required together with TrustedProxies and refused at boot when only one is set
	// (validateTrustedProxies): either alone is configuration that looks switched on and is not.
	TrustedProxyHeader string `yaml:"trusted_proxy_header"`
}

// EnrollURL returns the absolute link a person redeems an enrollment or password-reset token at,
// built from this surface's own PublicURL: unchanged, plus /enroll.html?token=<token> -- the one
// page every surface embeds under that exact name (web/embed.go, web/portal/embed.go). ok is false
// when PublicURL is empty, in which case enrollURL is empty too: task PUBLIC-URL's own policy is
// that an unconfigured public_url refuses to build a link at all rather than guessing a host, so
// every caller of this method decides for itself what "no URL" means for its own output --
// cmd/peart/user.go falls back to printing the raw token with an instruction,
// internal/httpapi/users.go's response simply omits the field.
func (s SurfaceConfig) EnrollURL(token string) (enrollURL string, ok bool) {
	if s.PublicURL == "" {
		return "", false
	}
	return s.PublicURL + "/enroll.html?" + url.Values{"token": {token}}.Encode(), true
}

// SessionConfig is docs/security.md section 3.3's own "timeout de inatividade e timeout absoluto,
// ambos configuráveis" -- shared by both surfaces, the same session policy for an internal
// pentester account and a portal client account alike. Either field left empty falls back to
// auth.DefaultTimeouts' own value; see Config.SessionTimeouts.
type SessionConfig struct {
	InactivityTimeout string `yaml:"inactivity_timeout"`
	AbsoluteTimeout   string `yaml:"absolute_timeout"`
}

// NotificationConfig is task NOTIFICATIONS-1's own trigger condition: which finding severities
// create a notification row when published. Empty or absent is an explicit default, not a boot
// error -- see Config.NotifySeverities.
type NotificationConfig struct {
	Severities []string `yaml:"severities"`
}

// WebhookConfig is task NOTIFICATIONS-3's own outbound push: a single HTTP endpoint PEART signs
// and posts each notification event to, after a finding publishes at a severity
// NotificationConfig.Severities names, or a report is released to the client portal. An empty URL
// is an explicit "off," the same "unconfigured degrades, is not a boot error" shape
// RenderConfig's own sidecar takes when a deployment has no use for it -- see Config.Webhook's own
// doc comment for where that is enforced. Secret is the shared HMAC-SHA256 key
// internal/webhook.HTTPDispatcher signs every request's body with, in the same "shared secret in
// config, sent as a header" shape Render.Token already establishes for the render sidecar's own
// bearer token, here a signature instead since the receiver is not code this installation controls.
// Timeout bounds a single dispatch attempt; empty falls back to internal/webhook's own default (see
// Config.WebhookTimeout).
type WebhookConfig struct {
	URL     string `yaml:"url"`
	Secret  string `yaml:"secret"`
	Timeout string `yaml:"timeout"`
}

// RenderConfig is how peart and peart-portal reach the WeasyPrint rendering sidecar
// (render/app.py): a base URL, the shared bearer Token render/app.py itself calls
// PEART_RENDER_TOKEN and checks against the X-Peart-Token header (internal/report/render.go),
// the work root staged files are written under, and how long a single render is allowed to run.
type RenderConfig struct {
	BaseURL  string `yaml:"base_url"`
	Token    string `yaml:"token"`
	WorkRoot string `yaml:"work_root"`
	Timeout  string `yaml:"timeout"`
}

// Config is PEART's own configuration, one shared file both binaries read
// (deploy/systemd/peart.service and peart-portal.service both pass the same
// --config /etc/peart/config.yaml): every setting either process needs to boot, plus the two
// surface-specific listen addresses.
type Config struct {
	DBPath        string `yaml:"db_path"`
	MasterKeyPath string `yaml:"master_key_path"`
	EvidenceRoot  string `yaml:"evidence_root"`
	RenditionRoot string `yaml:"rendition_root"`
	ReportRoot    string `yaml:"report_root"`
	// LogoRoot is where client logos (internal/httpapi.RegisterClientLogoRoutes) are written --
	// its own root, never evidence_root: a logo is client branding, not evidence, and the two must
	// never share retention, encryption or access rules by accident of sharing a directory.
	LogoRoot string `yaml:"logo_root"`
	// AvatarRoot is where internal account avatars (internal/httpapi.RegisterUserAvatarRoutes,
	// task 11.6) are written -- its own root, never LogoRoot: an avatar belongs to a person, a logo
	// to a client, and the two must never share retention or access rules by accident of sharing a
	// directory, the same reasoning LogoRoot's own doc comment gives against evidence_root.
	AvatarRoot string `yaml:"avatar_root"`
	// InstallationRoot is where the installation's own report-branding images (cover and header,
	// internal/store's installation_settings) are written -- its own root, never LogoRoot or
	// AvatarRoot: this branding belongs to the consultancy running PEART itself, not to any one
	// client or person, the same "never share a directory by accident" reasoning as both of those.
	InstallationRoot string `yaml:"installation_root"`

	Internal SurfaceConfig `yaml:"internal"`
	Portal   SurfaceConfig `yaml:"portal"`

	Session SessionConfig `yaml:"session"`

	// TLS is true when this deployment sits behind a reverse proxy that terminates TLS (or
	// terminates TLS itself, though PEART's own HTTP server never does; docs/security.md
	// section 11's own "para o caso legítimo de operar atrás de proxy reverso que termina TLS").
	// It is what SecurityHeaders' own secureTransport parameter is built from -- true sends HSTS,
	// matching "com TLS, envia HSTS" -- and Validate refuses false unless AcceptInsecureHTTP is
	// also explicitly true.
	TLS bool `yaml:"tls"`
	// AcceptInsecureHTTP is docs/security.md section 11's own "flag explícita de aceitação de
	// risco": the only way to run with TLS false. Its own name is the warning; there is
	// deliberately no shorter or friendlier alias for it.
	AcceptInsecureHTTP bool `yaml:"accept_insecure_http"`

	Render RenderConfig `yaml:"render"`

	Notification NotificationConfig `yaml:"notification"`
	Webhook      WebhookConfig      `yaml:"webhook"`
}

// Load reads and parses path as a Config. Unknown top-level keys are refused (yaml.v3's
// KnownFields), the same discipline internal/framework.Import applies to a catalogue file, for the
// same reason: a typo'd key here should be a load error, not a silently ignored setting an
// operator believes took effect. Load does not call Validate; a caller that wants a config it can
// actually run with calls both, in order -- see cmd/peart/config.go's own cmdConfig for why a dump
// command wants the two kept separate.
func Load(path string) (Config, error) {
	// path is always a CLI --config flag value (cmd/peart, cmd/peart-portal's own flag.String), read
	// once at process startup, never from an HTTP request -- CLAUDE.md invariant 17.
	data, err := os.ReadFile(path) //nolint:gosec // G304: operator-supplied CLI flag, see comment above
	if err != nil {
		return Config{}, fmt.Errorf("config: read %s: %w", path, err)
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("config: parse %s: %w", path, err)
	}
	// Normalized here, once, so every later reader of PublicURL -- Validate, EnrollURL, a future
	// caller -- sees the same value regardless of whether the operator wrote a trailing slash: the
	// same TrimRight internal/report.NewClient already applies to render.base_url for an identical
	// reason.
	cfg.Internal.PublicURL = strings.TrimRight(cfg.Internal.PublicURL, "/")
	cfg.Portal.PublicURL = strings.TrimRight(cfg.Portal.PublicURL, "/")
	return cfg, nil
}

// Validate reports every way cfg is not safe or complete enough for cmd/peart, the internal
// surface, to run with: a required path left empty, the render sidecar left unconfigured or still
// carrying the example file's own placeholder token, an unparsable render timeout, or TLS disabled
// with no explicit acknowledgement of the risk. It stops at the first problem, in field order,
// rather than collecting every one: an operator fixes a config file top to bottom, and reporting
// problem two before problem one is fixed would only have described state that is about to change
// anyway.
func (cfg Config) Validate() error {
	if err := cfg.validateCommon(); err != nil {
		return err
	}
	if err := cfg.validateWebhook(); err != nil {
		return err
	}
	return cfg.validateRender()
}

// ValidatePortal is cmd/peart-portal's own entry point, checking everything Validate does except
// the render.* block: cmd/peart-portal/serve.go's own cmdServe doc comment is explicit that this
// process never reads cfg.Render at all, so an empty or still-placeholder render.token -- which
// only cmd/peart's own PEART_RENDER_TOKEN environment override, not this process, is set up to
// supply on top of the shared config file -- must never be what blocks the portal from starting.
func (cfg Config) ValidatePortal() error {
	return cfg.validateCommon()
}

func (cfg Config) validateCommon() error {
	for _, field := range []struct {
		name, value string
	}{
		{"db_path", cfg.DBPath},
		{"master_key_path", cfg.MasterKeyPath},
		{"evidence_root", cfg.EvidenceRoot},
		{"rendition_root", cfg.RenditionRoot},
		{"report_root", cfg.ReportRoot},
		{"logo_root", cfg.LogoRoot},
		{"avatar_root", cfg.AvatarRoot},
		{"installation_root", cfg.InstallationRoot},
		{"internal.listen_addr", cfg.Internal.ListenAddr},
		{"portal.listen_addr", cfg.Portal.ListenAddr},
	} {
		if field.value == "" {
			return fmt.Errorf("config: %s is required", field.name)
		}
	}

	if err := cfg.validateMasterKeyLocation(); err != nil {
		return err
	}

	if err := validatePublicURL("internal.public_url", cfg.Internal.PublicURL, cfg.TLS); err != nil {
		return err
	}
	if err := validatePublicURL("portal.public_url", cfg.Portal.PublicURL, cfg.TLS); err != nil {
		return err
	}

	if err := validateTrustedProxies("internal", cfg.Internal); err != nil {
		return err
	}
	if err := validateTrustedProxies("portal", cfg.Portal); err != nil {
		return err
	}

	if !cfg.TLS && !cfg.AcceptInsecureHTTP {
		return errors.New("config: tls is false; set accept_insecure_http: true to acknowledge running " +
			"without TLS termination, or terminate TLS in front of this service")
	}

	if _, err := cfg.SessionTimeouts(); err != nil {
		return err
	}
	_, err := cfg.NotifySeverities()
	return err
}

// validateMasterKeyLocation refuses a master_key_path that is equal to, or nested inside, any
// directory PEART otherwise treats as data -- docs/security.md section 7.3's own "a chave mestra
// não pode estar no mesmo backup que os dados. Se estiver, a cifragem é teatro."
// internal/store/backup.go's own excludeMasterKey only protects the artefact `peart backup` itself
// produces; a filesystem-level backup (tar of the data directory, a Docker volume snapshot, rsync)
// has no such filter and would carry the key alongside everything it exists to protect. This is the
// same "negação por padrão verificada na inicialização, não em tempo de uso" policy every other rule
// in this function already follows, applied to key placement.
//
// render.work_root is checked here, in validateCommon, even though ValidatePortal's own doc comment
// is explicit that cmd/peart-portal never reads cfg.Render at all: the sidecar's work directory is a
// real risk regardless of which surface renders through it, and the field is already loaded by the
// time this runs. Do not move this check into validateRender to line it up with that division --
// doing so would silently stop protecting a portal-only boot. An empty work_root (unset, e.g. when a
// portal deployment's own config omits render entirely) is skipped rather than treated as a root: an
// empty string names no directory to be contained in, and validateRender is still what requires it
// be set for cmd/peart specifically.
//
// Symlinks are not resolved. docs/security.md section 2.2 already trusts the host operator by
// design, and resolving one here would require the key file to already exist -- false on a first
// boot, where internal/crypto.EnsureMasterIdentity is what creates it. This compares configured
// paths, not resolved ones, on purpose.
func (cfg Config) validateMasterKeyLocation() error {
	roots := []struct{ name, path string }{
		{"db_path", filepath.Dir(cfg.DBPath)},
		{"evidence_root", cfg.EvidenceRoot},
		{"rendition_root", cfg.RenditionRoot},
		{"report_root", cfg.ReportRoot},
		{"logo_root", cfg.LogoRoot},
		{"avatar_root", cfg.AvatarRoot},
		{"installation_root", cfg.InstallationRoot},
	}
	if cfg.Render.WorkRoot != "" {
		roots = append(roots, struct{ name, path string }{"render.work_root", cfg.Render.WorkRoot})
	}

	key, err := absClean(cfg.MasterKeyPath)
	if err != nil {
		return fmt.Errorf("config: master_key_path %q: %w", cfg.MasterKeyPath, err)
	}

	for _, root := range roots {
		rootAbs, err := absClean(root.path)
		if err != nil {
			return fmt.Errorf("config: %s %q: %w", root.name, root.path, err)
		}
		if key == rootAbs || isWithinDir(key, rootAbs) {
			return fmt.Errorf(
				"config: master_key_path %q must not be inside %s %q (resolves to %s)",
				cfg.MasterKeyPath, root.name, root.path, key,
			)
		}
	}
	return nil
}

// validatePublicURL checks name's own value, when set, is well-formed enough to build a real,
// user-facing link from: an absolute http or https URL naming a host, with no path, query or
// fragment of its own -- every link this codebase builds from it appends its own path
// (SurfaceConfig.EnrollURL's own /enroll.html?token=...), so a value that already carries one is
// more likely a copy-paste mistake (an API path, a leftover query string) than a deliberate choice.
// An empty value is always accepted here: whether public_url must be set at all is enforced only at
// the point a link actually needs building, never globally at boot (SurfaceConfig's own doc
// comment). requireHTTPS mirrors cfg.TLS: a deployment that terminates TLS in front of PEART handing
// out an http:// link in every invitation would be wrong in exactly the way this field exists to
// prevent, so it is refused at boot rather than only ever noticed by whoever clicks the link.
func validatePublicURL(name, value string, requireHTTPS bool) error {
	if value == "" {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("config: %s %q: %w", name, value, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: %s %q: scheme must be http or https", name, value)
	}
	if u.Host == "" {
		return fmt.Errorf("config: %s %q: must include a host", name, value)
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("config: %s %q: must be a bare origin, no path, query or fragment", name, value)
	}
	if requireHTTPS && u.Scheme != "https" {
		return fmt.Errorf("config: %s %q: must use https when tls is true", name, value)
	}
	return nil
}

// absClean resolves path to an absolute, cleaned form, so two configured paths -- one relative, one
// absolute, or either spelled with a trailing slash or a "." segment -- compare correctly instead of
// by coincidence of how the operator happened to write them.
func absClean(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// isWithinDir reports whether child names a path strictly inside parent (not parent itself; the
// caller already checks equality separately). filepath.Rel(parent, child) is what makes this
// correct: it returns the actual path from parent to child, climbing back out with a leading ".."
// whenever child is not really underneath parent, which is exactly what a plain
// strings.HasPrefix(child, parent) gets wrong -- "/var/lib/peart/db-backup" is not inside
// "/var/lib/peart/db", but a bare string prefix comparison would call it contained.
func isWithinDir(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && !strings.HasPrefix(rel, "..")
}

// SessionTimeouts resolves cfg.Session into the auth.Timeouts both cmd/peart/serve.go and
// cmd/peart-portal/serve.go build their own AuthService from. An empty field falls back to
// auth.DefaultTimeouts' own value (1 hour idle, 12 hours absolute) -- docs/security.md section
// 3.3's "ambos configuráveis" met without forcing every operator to name a value they are happy to
// leave at its default. inactivity_timeout is capped at auth.MaxInactivityTimeout;
// absolute_timeout has no upper bound of its own but must be at least as long as the resolved
// inactivity timeout, or the idle clock would never get the chance to fire before the absolute one
// already had.
func (cfg Config) SessionTimeouts() (auth.Timeouts, error) {
	inactivity := auth.DefaultTimeouts.Inactivity
	if cfg.Session.InactivityTimeout != "" {
		d, err := time.ParseDuration(cfg.Session.InactivityTimeout)
		if err != nil {
			return auth.Timeouts{}, fmt.Errorf("config: session.inactivity_timeout %q: %w", cfg.Session.InactivityTimeout, err)
		}
		if d <= 0 {
			return auth.Timeouts{}, fmt.Errorf("config: session.inactivity_timeout %q must be positive", cfg.Session.InactivityTimeout)
		}
		if d > auth.MaxInactivityTimeout {
			return auth.Timeouts{}, fmt.Errorf(
				"config: session.inactivity_timeout %q exceeds the maximum of %s", cfg.Session.InactivityTimeout, auth.MaxInactivityTimeout)
		}
		inactivity = d
	}

	absolute := auth.DefaultTimeouts.Absolute
	if cfg.Session.AbsoluteTimeout != "" {
		d, err := time.ParseDuration(cfg.Session.AbsoluteTimeout)
		if err != nil {
			return auth.Timeouts{}, fmt.Errorf("config: session.absolute_timeout %q: %w", cfg.Session.AbsoluteTimeout, err)
		}
		if d <= 0 {
			return auth.Timeouts{}, fmt.Errorf("config: session.absolute_timeout %q must be positive", cfg.Session.AbsoluteTimeout)
		}
		absolute = d
	}

	if absolute < inactivity {
		return auth.Timeouts{}, fmt.Errorf(
			"config: session.absolute_timeout (%s) is shorter than session.inactivity_timeout (%s)", absolute, inactivity)
	}
	return auth.Timeouts{Inactivity: inactivity, Absolute: absolute}, nil
}

// DefaultNotifySeverities is what NotifySeverities resolves to when notification.severities is
// empty or absent in the config file.
var DefaultNotifySeverities = []domain.Severity{domain.SeverityCritical, domain.SeverityHigh}

// NotifySeverities resolves cfg.Notification.Severities into the severities store.Publish (task
// NOTIFICATIONS-1) checks a finding's own effective severity against before writing a notification
// row, falling back to DefaultNotifySeverities when the list is empty -- the same "empty is an
// explicit default, not a boot error" shape SessionTimeouts already gives inactivity_timeout. Each
// configured string is validated the same way any other severity value in this codebase is,
// through domain.ParseSeverity, so a typo (e.g. "critcal") is a boot error, not a silently-never-
// matching entry nobody notices until the finding it should have announced never does.
func (cfg Config) NotifySeverities() ([]domain.Severity, error) {
	if len(cfg.Notification.Severities) == 0 {
		return DefaultNotifySeverities, nil
	}
	out := make([]domain.Severity, len(cfg.Notification.Severities))
	for i, raw := range cfg.Notification.Severities {
		sev, err := domain.ParseSeverity(raw)
		if err != nil {
			return nil, fmt.Errorf("config: notification.severities[%d] %q: %w", i, raw, err)
		}
		out[i] = sev
	}
	return out, nil
}

// DefaultWebhookTimeout is what WebhookTimeout resolves to when webhook.timeout is empty --
// generous enough for a relay endpoint under normal load, short enough that a dead one never holds
// up the background goroutine internal/httpapi's own dispatch runs in for long.
const DefaultWebhookTimeout = 5 * time.Second

// WebhookTimeout resolves cfg.Webhook.Timeout into the duration internal/webhook.NewHTTPDispatcher
// bounds every dispatch attempt to, falling back to DefaultWebhookTimeout when empty -- the same
// "empty is an explicit default, not a boot error" shape SessionTimeouts and NotifySeverities both
// already give their own fields. Called (and its error surfaced at boot) only when
// cfg.Webhook.URL is actually set: an unconfigured webhook never constructs a dispatcher at all
// (WebhookConfig's own doc comment), so a malformed timeout on an otherwise-unused block must never
// be why this process refuses to start.
func (cfg Config) WebhookTimeout() (time.Duration, error) {
	if cfg.Webhook.Timeout == "" {
		return DefaultWebhookTimeout, nil
	}
	d, err := time.ParseDuration(cfg.Webhook.Timeout)
	if err != nil {
		return 0, fmt.Errorf("config: webhook.timeout %q: %w", cfg.Webhook.Timeout, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("config: webhook.timeout %q must be positive", cfg.Webhook.Timeout)
	}
	return d, nil
}

// validateWebhook checks cfg.Webhook only when a URL is configured -- an empty URL is the
// documented "off" (WebhookConfig's own doc comment) and skips every other check here entirely, the
// same way validateMasterKeyLocation skips an empty render.work_root. A configured URL with no
// secret would sign nothing meaningful, so it is refused here at boot exactly like
// render.token's own emptiness is (validateRender), rather than left to fail every dispatch
// attempt at runtime silently logged and never seen. Internal-surface only, called from Validate,
// never ValidatePortal: the portal never publishes a finding or releases a report, so it never
// dispatches this webhook and must never refuse to start over a block it will never read, the same
// reasoning ValidatePortal's own doc comment already gives for skipping render.* entirely.
func (cfg Config) validateWebhook() error {
	if cfg.Webhook.URL == "" {
		return nil
	}
	// Unlike SurfaceConfig.PublicURL (validatePublicURL), a webhook endpoint is expected to carry
	// its own path -- "https://hooks.example.com/services/T0/B0/XXX" is an ordinary relay URL, not
	// a copy-paste mistake -- so only scheme and host are checked here, not path/query/fragment.
	u, err := url.Parse(cfg.Webhook.URL)
	if err != nil {
		return fmt.Errorf("config: webhook.url %q: %w", cfg.Webhook.URL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("config: webhook.url %q: scheme must be http or https", cfg.Webhook.URL)
	}
	if u.Host == "" {
		return fmt.Errorf("config: webhook.url %q: must include a host", cfg.Webhook.URL)
	}
	if cfg.TLS && u.Scheme != "https" {
		return fmt.Errorf("config: webhook.url %q: must use https when tls is true", cfg.Webhook.URL)
	}

	if cfg.Webhook.Secret == "" {
		return errors.New("config: webhook.secret is required when webhook.url is set")
	}
	_, err = cfg.WebhookTimeout()
	return err
}

func (cfg Config) validateRender() error {
	for _, field := range []struct {
		name, value string
	}{
		{"render.base_url", cfg.Render.BaseURL},
		{"render.work_root", cfg.Render.WorkRoot},
	} {
		if field.value == "" {
			return fmt.Errorf("config: %s is required", field.name)
		}
	}

	if cfg.Render.Token == "" {
		return errors.New("config: render.token is required; there is no default")
	}
	if cfg.Render.Token == insecurePlaceholder {
		return fmt.Errorf("config: render.token is still the example file's own placeholder %q", insecurePlaceholder)
	}

	if cfg.Render.Timeout == "" {
		return errors.New("config: render.timeout is required")
	}
	d, err := time.ParseDuration(cfg.Render.Timeout)
	if err != nil {
		return fmt.Errorf("config: render.timeout %q: %w", cfg.Render.Timeout, err)
	}
	if d <= 0 {
		return fmt.Errorf("config: render.timeout %q must be positive", cfg.Render.Timeout)
	}

	return nil
}

// Masked returns a copy of cfg with every sensitive field replaced by redacted. It is the only
// form of a Config this package's own caller should ever print, log, or otherwise let leave the
// process: see cmd/peart/config.go's cmdConfig, the command docs/security.md section 11 requires
// to mask every secret in its own output.
func (cfg Config) Masked() Config {
	cfg.Render.Token = redacted
	cfg.Webhook.Secret = redacted
	return cfg
}
