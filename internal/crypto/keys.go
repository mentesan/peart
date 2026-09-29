// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"filippo.io/age"
)

// redactedPlaceholder is what MasterIdentity prints instead of key material, everywhere it can:
// String, GoString, and by extension every fmt verb and every log call that ever receives a
// MasterIdentity value or a struct containing one.
const redactedPlaceholder = "crypto.MasterIdentity{REDACTED}"

// MasterIdentity is the installation's own age identity: per docs/adr/0008 and
// docs/security.md section 7.2, the one key everything else in this system's encryption hierarchy
// is ultimately protected by. It is never stored in the database, and its private key material is
// reachable only through ExportUnsafe, a name chosen to be impossible to call by accident. Every
// other way of turning a MasterIdentity into text -- String, GoString, and so every %v, %+v, %#v,
// log.Print and json.Marshal that ever touches one, directly or nested inside another struct --
// prints redactedPlaceholder instead. See TestMasterIdentityNeverLeaksThroughConfigDump.
//
// It wraps age's HybridIdentity, not the older X25519Identity: the age package's own doc comment
// now calls Hybrid "the standard age private key" and X25519 "the standard pre-quantum" one, and a
// master identity meant to outlive the installation is exactly the kind of secret worth the
// post-quantum margin, at no compatibility cost for a new installation with no existing age files
// to read.
type MasterIdentity struct {
	identity *age.HybridIdentity
}

// GenerateMasterIdentity creates a brand new master identity. It does not persist it; Save does.
func GenerateMasterIdentity() (*MasterIdentity, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, fmt.Errorf("crypto: generate master identity: %w", err)
	}
	return &MasterIdentity{identity: id}, nil
}

// LoadMasterIdentity reads the master identity from path, in age's own identity-file text format
// (one "AGE-SECRET-KEY-..." line, "#" comments ignored): docs/security.md section 7.2's "carregada
// de caminho indicado por configuração." path must contain exactly one identity, and it must be a
// post-quantum hybrid one; anything else is refused rather than guessed at.
func LoadMasterIdentity(path string) (*MasterIdentity, error) {
	// G304 false positive: every caller passes an operator-supplied CLI flag or config.yaml's own
	// master_key_path, read once at process startup -- CLAUDE.md invariant 17 ("nenhum caminho de
	// arquivo derivado de dado do usuário"), the same reasoning internal/config.Load's own G304
	// suppression documents.
	f, err := os.Open(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("crypto: load master identity: %w", err)
	}
	defer func() {
		_ = f.Close()
	}()

	identities, err := age.ParseIdentities(f)
	if err != nil {
		return nil, fmt.Errorf("crypto: load master identity: %w", err)
	}
	if len(identities) != 1 {
		return nil, fmt.Errorf("crypto: load master identity: %s contains %d identities, want exactly 1", path, len(identities))
	}
	hybrid, ok := identities[0].(*age.HybridIdentity)
	if !ok {
		return nil, fmt.Errorf("crypto: load master identity: %s does not contain a post-quantum hybrid identity", path)
	}
	return &MasterIdentity{identity: hybrid}, nil
}

// Save writes m to path in age's identity-file format, with permission 0600, owned by whichever
// user runs this process: docs/security.md section 7.2's explicit requirement, "gravado em arquivo
// com permissão 0600 pertencente ao usuário do serviço." Save refuses to overwrite an existing
// file: silently replacing an installation's master identity would make every engagement key it
// already wraps permanently unrecoverable, which is exactly the loss docs/security.md section 7.3
// asks the operator to be warned about, not something this function does to them by accident.
func (m *MasterIdentity) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("crypto: save master identity: %w", err)
	}
	// G304 false positive: see LoadMasterIdentity's own suppression above -- path is always
	// operator-supplied here too.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec
	if err != nil {
		return fmt.Errorf("crypto: save master identity: %w", err)
	}
	return m.writeAndClose(f)
}

// writeAndClose writes m's identity text into the already-open f and closes it, the shared tail
// both Save (a brand new file) and EnsureMasterIdentity's empty-placeholder case (an existing file,
// truncated in place) need identically once each has decided, its own way, which *os.File to hand
// it.
func (m *MasterIdentity) writeAndClose(f *os.File) (err error) {
	defer func() {
		err = errors.Join(err, f.Close())
	}()

	if _, err := fmt.Fprintf(f, "# peart installation master identity -- see docs/security.md section 7\n%s\n", m.identity.String()); err != nil {
		return fmt.Errorf("crypto: save master identity: %w", err)
	}
	// OpenFile's mode is subject to the process umask, which can only ever remove bits from what
	// was requested, never add them -- 0600 has none to remove -- but Chmod on the still-open
	// descriptor makes the permission exactly 0600 a guarantee rather than something that happens
	// to be true under the umask values this was tested with.
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("crypto: save master identity: %w", err)
	}
	return nil
}

// EnsureMasterIdentity loads the master identity from path if a file is already there, or
// generates and saves a new one if not: docs/security.md section 7.2's "primeiro boot" behaviour.
// generated reports which of the two happened, so a caller (the eventual first-boot flow) knows
// whether to show the operator the "here is your new master identity, store it separately" warning
// docs/security.md section 7.3 asks for.
//
// A path that exists but is empty is treated the same as one that does not exist at all: the
// documented Docker bootstrap (README.md, compose.yaml) has the operator "touch secrets/master.key"
// and chown it to the service's own uid before the first "docker compose up", solely so the bind
// mount resolves to a file Docker mounts into, not a directory Docker would substitute for a
// missing source. That grants write access to the file itself, never to its containing directory
// (a single-file bind mount has no reason to touch the directory's own ownership), so the empty
// placeholder is overwritten in place -- opened and truncated, the same descriptor Save's own
// O_CREATE|O_EXCL path would refuse to hand back a second time -- rather than removed first, which
// would need exactly the directory permission this bootstrap never grants. This can never destroy
// real key material: an empty file was never a valid identity to begin with, and LoadMasterIdentity
// would already have refused it with "0 identities, want exactly 1" the moment it was non-empty.
func EnsureMasterIdentity(path string) (identity *MasterIdentity, generated bool, err error) {
	stat, statErr := os.Stat(path)
	switch {
	case statErr != nil && !errors.Is(statErr, os.ErrNotExist):
		return nil, false, fmt.Errorf("crypto: ensure master identity: %w", statErr)
	case statErr == nil && stat.Size() > 0:
		// Unix permission semantics: PEART targets Linux/Unix (handbook's own posture.md), so a
		// POSIX mode check is the right guard here. Save already guarantees 0600 on creation
		// (writeAndClose's own Chmod), but that says nothing about a key that already existed by
		// the time this process started -- a manual chmod, a backup restored with looser
		// permissions, a file another process put there. Refusing to boot closes exactly that
		// window, the same "seguro por padrão, recusado quando inseguro" policy
		// config.validateMasterKeyLocation already applies to where the key lives, applied here to
		// how it is protected. No auto-Chmod: silently re-tightening it would hide that something
		// loosened it in the first place, less honest than refusing and letting the operator fix it.
		//
		// Deliberately not in LoadMasterIdentity itself: cmd/peart/backup.go's own -key flag also
		// calls that function, for an explicit, operator-driven recovery action where refusing over
		// a permission bit would be an obstacle, not a protection. Keep this check at the boot path
		// only -- do not "simplify" by moving it down into LoadMasterIdentity later.
		if mode := stat.Mode().Perm(); mode&0o077 != 0 {
			return nil, false, fmt.Errorf(
				"crypto: ensure master identity: %s has mode %04o, must not grant group or other permissions "+
					"(want 0600, or 0400 for read-only)",
				path, mode,
			)
		}
		identity, err = LoadMasterIdentity(path)
		return identity, false, err
	}

	identity, err = GenerateMasterIdentity()
	if err != nil {
		return nil, false, err
	}

	if statErr == nil {
		// G304 false positive: see LoadMasterIdentity's own suppression above -- path is always
		// operator-supplied here too.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec
		if err != nil {
			return nil, false, fmt.Errorf("crypto: ensure master identity: overwrite empty placeholder %s: %w", path, err)
		}
		if err := identity.writeAndClose(f); err != nil {
			return nil, false, err
		}
		return identity, true, nil
	}

	if err := identity.Save(path); err != nil {
		return nil, false, err
	}
	return identity, true, nil
}

// Recipient returns m's public recipient: what a caller encrypts to so that only m can decrypt the
// result. A recipient is not secret and is meant to be shared -- wrapping a per-engagement key
// (task 3.2) is the first place this gets used -- unlike everything else about a MasterIdentity.
func (m *MasterIdentity) Recipient() *age.HybridRecipient {
	return m.identity.Recipient()
}

// ExportUnsafe returns m's raw age identity text: the actual secret key material, in the same
// format Save writes to disk. The name is deliberately alarming. Every other way to interact with
// a MasterIdentity in this package keeps the key material out of reach; this is the one, explicit
// exception, for the one legitimate reason to need it -- cmd/peart's export-key subcommand, which
// exists because docs/security.md section 7.3 requires "um comando explícito de exportação da
// chave, com aviso claro" that losing the master identity means losing every evidence file for
// good.
func (m *MasterIdentity) ExportUnsafe() string {
	return m.identity.String()
}

// String implements fmt.Stringer. It never prints key material, whether m is formatted directly or
// as a field of another struct: see TestMasterIdentityNeverLeaksThroughConfigDump.
func (m *MasterIdentity) String() string {
	return redactedPlaceholder
}

// GoString implements fmt.GoStringer, the interface the %#v verb prefers, for the same reason
// String exists.
func (m *MasterIdentity) GoString() string {
	return redactedPlaceholder
}
