// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	sqlite "modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"
)

func formatTime(t time.Time) string {
	return t.Format(time.RFC3339)
}

// isConstraintViolation reports whether err is any SQLite constraint failure: CHECK, UNIQUE, NOT
// NULL, or a foreign key enforced through SQLite's internal trigger mechanism, which is how ON
// DELETE RESTRICT is implemented. That last case is why this checks the primary SQLITE_CONSTRAINT
// class (code 19) rather than the more specific SQLITE_CONSTRAINT_FOREIGNKEY code: a RESTRICT
// violation surfaces as SQLITE_CONSTRAINT_TRIGGER (1811), not SQLITE_CONSTRAINT_FOREIGNKEY (787),
// verified empirically against this driver rather than assumed from the extended code's name.
func isConstraintViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return sqliteErr.Code()&0xff == sqlitelib.SQLITE_CONSTRAINT
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

// Client is a pentest client: the consultancy's customer, and the parent of every Engagement.
// Unlike Engagement and everything below it, a Client is not itself engagement-scoped data -- it
// is the scope one level up -- so its store methods take no additional scope parameter.
type Client struct {
	ID          string
	LegalName   string
	DisplayName string
	Notes       string
	IsActive    bool
	// LogoPath and LogoMime are set together, by SetClientLogo, and cleared together, by
	// DeleteClientLogo: either both are nil (no logo uploaded) or both are set (LogoPath's file, on
	// disk, is LogoMime, detected at ingest -- see migrations/0006_client_logo_mime.sql).
	LogoPath  *string
	LogoMime  *string
	CreatedAt string
	UpdatedAt string
}

// ClientInput is the subset of Client a caller supplies on create or update. Defaulting an omitted
// optional field, such as IsActive, is the HTTP decoding layer's job (a later phase): by the time
// a value reaches this package, it is the value to write, not a hint that still needs interpreting.
type ClientInput struct {
	LegalName   string
	DisplayName string
	Notes       string
	IsActive    bool
}

// ErrClientHasEngagements means DeleteClient was refused because at least one Engagement still
// references the client. engagement.client_id is declared ON DELETE RESTRICT so that deleting a
// client can never silently orphan or destroy engagement history.
var ErrClientHasEngagements = errors.New("store: client has engagements")

// ErrClientHasPortalAccounts means DeleteClient was refused because at least one portal account
// still belongs to the client. user_account.client_id is the second ON DELETE RESTRICT reference to
// client, and it became reachable from the interface when the client screen grew the portal access
// roster (task CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE).
//
// It exists because the refusal used to say "has engagements" for this case too: SQLite reports the
// class of the violated constraint and not which foreign key failed, so a client with no engagement
// at all and one portal account was refused with a reason that sent the operator looking for
// engagements that were not there (task THE-REFUSAL-NAMES-WHAT-IS-HOLDING-THE-CLIENT).
var ErrClientHasPortalAccounts = errors.New("store: client has portal accounts")

// CreateClient inserts a new Client.
func (s *Store) CreateClient(ctx context.Context, in ClientInput) (Client, error) {
	now := formatTime(time.Now().UTC())
	c := Client{
		ID:          s.ids.NewULID(time.Now().UTC()),
		LegalName:   in.LegalName,
		DisplayName: in.DisplayName,
		Notes:       in.Notes,
		IsActive:    in.IsActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO client (id, legal_name, display_name, notes, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.LegalName, c.DisplayName, c.Notes, c.IsActive, c.CreatedAt, c.UpdatedAt,
	)
	if err != nil {
		return Client{}, fmt.Errorf("store: create client: %w", err)
	}
	return c, nil
}

// GetClient returns the Client identified by id, or ErrNotFound.
func (s *Store) GetClient(ctx context.Context, id string) (Client, error) {
	var c Client
	err := s.db.QueryRowContext(ctx, `
		SELECT id, legal_name, display_name, notes, is_active, logo_path, logo_mime, created_at, updated_at
		FROM client WHERE id = ?`, id,
	).Scan(&c.ID, &c.LegalName, &c.DisplayName, &c.Notes, &c.IsActive, &c.LogoPath, &c.LogoMime, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Client{}, fmt.Errorf("store: get client %s: %w", id, wrapNotFound(err))
	}
	return c, nil
}

// ClientListItem is one row of ListClients: the Client plus its engagement count, computed for the
// current page only (task CLIENTS-REDESIGN) -- the same split store.EngagementListItem already
// keeps from the plain Engagement for its own finding counters, so GetClient and the canonical
// Client type stay untouched by a listing-only concept of "how many engagements."
type ClientListItem struct {
	Client
	// EngagementCount is the client's total engagement count, zero when it has none.
	EngagementCount int
}

// ListClients returns clients whose legal or display name contains query (case sensitive; SQLite's
// default LIKE collation for ASCII, which is what every other text search in this codebase already
// relies on), ordered by id -- a ULID, so this is also creation order -- starting strictly after
// the id named by after, up to limit rows. query and after empty mean "no filter" and "from the
// start" respectively; this is the keyset shape internal/httpapi/page.go's Paginate expects,
// including that a caller wanting page detection passes limit one larger than the page size it
// actually wants to show.
//
// Engagement counts are read in one aggregated query restricted to the ids this page already
// selected -- never a query against the engagement table at large -- the same shape
// findingTalliesByEngagement already establishes for ListEngagements' own finding counters.
func (s *Store) ListClients(ctx context.Context, query, after string, limit int) ([]ClientListItem, error) {
	clients, err := listClientRows(ctx, s.db, query, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list clients: %w", err)
	}

	ids := make([]string, len(clients))
	for i, c := range clients {
		ids[i] = c.ID
	}
	counts, err := engagementCountsByClient(ctx, s.db, ids)
	if err != nil {
		return nil, fmt.Errorf("store: list clients: %w", err)
	}

	items := make([]ClientListItem, len(clients))
	for i, c := range clients {
		items[i] = ClientListItem{Client: c, EngagementCount: counts[c.ID]}
	}
	return items, nil
}

// listClientRows runs ListClients' own filter/keyset/order query and scans every matching row --
// split out from ListClients so that function's own defer-based rows.Close lives beside the query
// it belongs to, instead of spanning the engagement-count aggregation that follows it.
func listClientRows(ctx context.Context, q querier, query, after string, limit int) (clients []Client, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, legal_name, display_name, notes, is_active, logo_path, logo_mime, created_at, updated_at
		FROM client
		WHERE (? = '' OR legal_name LIKE '%' || ? || '%' OR display_name LIKE '%' || ? || '%')
		  AND (? = '' OR id > ?)
		ORDER BY id
		LIMIT ?`,
		query, query, query, after, after, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.ID, &c.LegalName, &c.DisplayName, &c.Notes, &c.IsActive, &c.LogoPath, &c.LogoMime, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return clients, nil
}

// engagementCountsByClient returns, for each id in clientIDs, its total Engagement count -- zero
// for a client with none. Restricted to clientIDs, the same "never query the table at large"
// discipline findingTalliesByEngagement already establishes for ListEngagements' own counters.
func engagementCountsByClient(ctx context.Context, q querier, clientIDs []string) (counts map[string]int, err error) {
	counts = make(map[string]int, len(clientIDs))
	if len(clientIDs) == 0 {
		return counts, nil
	}

	placeholders := make([]string, len(clientIDs))
	args := make([]any, len(clientIDs))
	for i, id := range clientIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT client_id, COUNT(*)
		FROM engagement
		WHERE client_id IN (%s)
		GROUP BY client_id`, strings.Join(placeholders, ","))

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	for rows.Next() {
		var clientID string
		var count int
		if err := rows.Scan(&clientID, &count); err != nil {
			return nil, err
		}
		counts[clientID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

// UpdateClient overwrites the editable fields of the Client identified by id.
func (s *Store) UpdateClient(ctx context.Context, id string, in ClientInput) (Client, error) {
	now := formatTime(time.Now().UTC())
	result, err := s.db.ExecContext(ctx, `
		UPDATE client SET legal_name = ?, display_name = ?, notes = ?, is_active = ?, updated_at = ?
		WHERE id = ?`,
		in.LegalName, in.DisplayName, in.Notes, in.IsActive, now, id,
	)
	if err != nil {
		return Client{}, fmt.Errorf("store: update client %s: %w", id, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return Client{}, fmt.Errorf("store: update client %s: %w", id, err)
	}
	return s.GetClient(ctx, id)
}

// DeleteClient removes the Client identified by id. Two things can hold a client, both declared ON
// DELETE RESTRICT, and each is refused with its own error: an Engagement that references it
// (ErrClientHasEngagements) and a portal account that belongs to it (ErrClientHasPortalAccounts).
//
// What holds the client is looked up rather than inferred from the delete failing, and that is the
// whole point of this shape. The driver reports that a constraint failed, never which foreign key
// failed, so mapping the failure to one of the two reasons is guessing -- and guessing is how this
// function spent a release telling operators that a client with no engagements had engagements.
//
// The lookup and the delete share one transaction, so nothing can attach itself to the client
// between being counted and being deleted.
func (s *Store) DeleteClient(ctx context.Context, id string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var engagements, portalAccounts int
		if err := tx.QueryRowContext(ctx, `
			SELECT
				(SELECT count(*) FROM engagement WHERE client_id = ?),
				(SELECT count(*) FROM user_account WHERE client_id = ?)`, id, id,
		).Scan(&engagements, &portalAccounts); err != nil {
			return fmt.Errorf("count what holds client: %w", err)
		}
		// Engagements first when both hold it, so the answer never depends on which constraint
		// SQLite would have reached: engagement history is the heavier of the two to move, and an
		// operator who clears it still has to come back for the accounts either way.
		if engagements > 0 {
			return ErrClientHasEngagements
		}
		if portalAccounts > 0 {
			return ErrClientHasPortalAccounts
		}

		result, err := tx.ExecContext(ctx, `DELETE FROM client WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("delete client: %w", err)
		}
		return requireRowsAffected(result)
	})
	if err != nil {
		// The sentinels travel bare, not wrapped: WithTx adds its own "transaction" prefix, and a
		// refusal a caller matches with errors.Is should not carry the plumbing that produced it
		// into whatever gets logged next to it.
		for _, sentinel := range []error{ErrClientHasEngagements, ErrClientHasPortalAccounts, ErrNotFound} {
			if errors.Is(err, sentinel) {
				return sentinel
			}
		}
		return fmt.Errorf("store: delete client %s: %w", id, err)
	}
	return nil
}

// clientLogoFilePath joins root and the storage path SetClientLogo assigns: a bare ULID, no
// extension -- the same "random name, no user-derived component" discipline evidence storage
// follows (docs/security.md section 5 step 7), reused here rather than invented separately.
func clientLogoFilePath(root, storagePath string) string {
	return filepath.Join(root, storagePath)
}

// SetClientLogo replaces the Client identified by clientID's logo with ingested's bytes -- already
// run through evidence.Ingest by the caller, so classified by magic bytes, dimension checked and
// reencoded exactly as any other uploaded image would be -- and stores them unencrypted under root,
// unlike evidence: a client is not engagement-scoped, so it has no engagement data key to encrypt
// to in the first place, and a logo is not confidential pentest material, it is the same asset that
// appears on the public cover of every report for this client. Any previous logo file is removed
// only after the new one is safely written and the database row updated, so a failed upload never
// leaves the client without the logo it had before.
func (s *Store) SetClientLogo(ctx context.Context, clientID string, ingested *evidence.Result, root string) (Client, error) {
	previous, err := s.GetClient(ctx, clientID)
	if err != nil {
		return Client{}, fmt.Errorf("store: set logo of client %s: %w", clientID, err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := clientLogoFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return Client{}, fmt.Errorf("store: set logo of client %s: create logo directory: %w", clientID, err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return Client{}, fmt.Errorf("store: set logo of client %s: write logo file: %w", clientID, err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE client SET logo_path = ?, logo_mime = ?, updated_at = ? WHERE id = ?`,
		id, ingested.MIME, now, clientID,
	); err != nil {
		_ = os.Remove(fullPath)
		return Client{}, fmt.Errorf("store: set logo of client %s: %w", clientID, err)
	}

	if previous.LogoPath != nil {
		_ = os.Remove(clientLogoFilePath(root, *previous.LogoPath))
	}
	return s.GetClient(ctx, clientID)
}

// DeleteClientLogo removes the Client identified by clientID's logo file and clears logo_path and
// logo_mime. It is not an error to call this when the client has no logo; there is simply nothing
// to do.
func (s *Store) DeleteClientLogo(ctx context.Context, clientID, root string) (Client, error) {
	c, err := s.GetClient(ctx, clientID)
	if err != nil {
		return Client{}, fmt.Errorf("store: delete logo of client %s: %w", clientID, err)
	}
	if c.LogoPath == nil {
		return c, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE client SET logo_path = NULL, logo_mime = NULL, updated_at = ? WHERE id = ?`,
		now, clientID,
	); err != nil {
		return Client{}, fmt.Errorf("store: delete logo of client %s: %w", clientID, err)
	}

	if err := os.Remove(clientLogoFilePath(root, *c.LogoPath)); err != nil && !os.IsNotExist(err) {
		return Client{}, fmt.Errorf("store: delete logo of client %s: remove file: %w", clientID, err)
	}
	return s.GetClient(ctx, clientID)
}

// ErrNoClientLogo means the Client identified by clientID has no logo stored: LogoPath is nil.
var ErrNoClientLogo = errors.New("store: client has no logo")

// ReadClientLogo returns the raw bytes and detected MIME type of the Client identified by
// clientID's stored logo, or ErrNotFound if clientID does not name an existing Client, or
// ErrNoClientLogo if it does but has none. Reading the file lives here, next to SetClientLogo and
// DeleteClientLogo, rather than in internal/httpapi, the same "no I/O outside this package" split
// evidence.go's WriteEvidenceContent already establishes for evidence content.
func (s *Store) ReadClientLogo(ctx context.Context, clientID, root string) (data []byte, mime string, err error) {
	c, err := s.GetClient(ctx, clientID)
	if err != nil {
		return nil, "", fmt.Errorf("store: read logo of client %s: %w", clientID, err)
	}
	if c.LogoPath == nil {
		return nil, "", fmt.Errorf("store: read logo of client %s: %w", clientID, ErrNoClientLogo)
	}

	data, err = os.ReadFile(clientLogoFilePath(root, *c.LogoPath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read logo of client %s: %w", clientID, err)
	}
	return data, *c.LogoMime, nil
}

// requireRowsAffected returns ErrNotFound if result reports zero affected rows -- the shape every
// scoped UPDATE and DELETE in this file checks after the fact, since "the WHERE clause matched
// nothing" and "the row does not exist, or does not belong to the scope claimed" are the same
// outcome and must be reported identically.
func requireRowsAffected(result sql.Result) error {
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Client contacts
// ---------------------------------------------------------------------------

// ClientContact is a person at a Client, optionally flagged as an authoriser: someone who signed
// off on the test window and appears on the cover of every report for that client's engagements.
type ClientContact struct {
	ID           string
	ClientID     string
	Name         string
	Email        *string
	Phone        *string
	Role         string
	IsAuthorizer bool
	CreatedAt    string
}

// ClientContactInput is the subset of ClientContact a caller supplies through ReplaceClientContacts.
type ClientContactInput struct {
	Name         string
	Email        *string
	Phone        *string
	Role         string
	IsAuthorizer bool
}

// ListClientContacts returns every contact for the Client identified by clientID, oldest first.
func (s *Store) ListClientContacts(ctx context.Context, clientID string) ([]ClientContact, error) {
	return listClientContacts(ctx, s.db, clientID)
}

func listClientContacts(ctx context.Context, q querier, clientID string) (contacts []ClientContact, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, client_id, name, email, phone, role, is_authorizer, created_at
		FROM client_contact WHERE client_id = ? ORDER BY created_at, id`, clientID)
	if err != nil {
		return nil, fmt.Errorf("store: list contacts of client %s: %w", clientID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c ClientContact
		if err := rows.Scan(&c.ID, &c.ClientID, &c.Name, &c.Email, &c.Phone, &c.Role, &c.IsAuthorizer, &c.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: list contacts of client %s: %w", clientID, err)
		}
		contacts = append(contacts, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list contacts of client %s: %w", clientID, err)
	}
	return contacts, nil
}

// ReplaceClientContacts replaces the entire contact list of the Client identified by clientID with
// in, matching the API's PUT-the-whole-list semantics: the old set is deleted and the new set
// inserted in the same transaction, so a caller never observes a partial list. It returns
// ErrNotFound if clientID does not name an existing Client.
func (s *Store) ReplaceClientContacts(ctx context.Context, clientID string, in []ClientContactInput) ([]ClientContact, error) {
	var contacts []ClientContact
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM client WHERE id = ?`, clientID).Scan(&exists); err != nil {
			return fmt.Errorf("check client %s exists: %w", clientID, err)
		}
		if exists == 0 {
			return ErrNotFound
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM client_contact WHERE client_id = ?`, clientID); err != nil {
			return fmt.Errorf("clear contacts of client %s: %w", clientID, err)
		}

		now := formatTime(time.Now().UTC())
		for _, ci := range in {
			c := ClientContact{
				ID:           s.ids.NewULID(time.Now().UTC()),
				ClientID:     clientID,
				Name:         ci.Name,
				Email:        ci.Email,
				Phone:        ci.Phone,
				Role:         ci.Role,
				IsAuthorizer: ci.IsAuthorizer,
				CreatedAt:    now,
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO client_contact (id, client_id, name, email, phone, role, is_authorizer, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				c.ID, c.ClientID, c.Name, c.Email, c.Phone, c.Role, c.IsAuthorizer, c.CreatedAt,
			); err != nil {
				return fmt.Errorf("insert contact of client %s: %w", clientID, err)
			}
			contacts = append(contacts, c)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: replace contacts of client %s: %w", clientID, err)
	}
	return contacts, nil
}

// ---------------------------------------------------------------------------
// Engagement
// ---------------------------------------------------------------------------

// Engagement is one pentest engagement against a Client. Code is assigned once, by
// CreateEngagement, and is never part of EngagementInput: there is consequently no code path
// through this package's exported surface that could write a new value into it after creation.
type Engagement struct {
	ID         string
	ClientID   string
	Code       string
	Title      string
	Status     domain.EngagementStatus
	LeadUserID *string
	StartsOn   *string
	EndsOn     *string
	// TestWindowStart and TestWindowEnd are wall time as a person declared it, "YYYY-MM-DDTHH:MM",
	// which is what a datetime-local produces, with the engagement's own Timezone beside them giving
	// the meaning. They are not instants and nothing here converts them: they are written, loaded
	// and printed (task THE-WINDOW-IS-NOT-A-TIMESTAMP).
	//
	// Storing an instant instead would be worse, and the reason is worth having here rather than
	// only in docs/data-model.md, because this is where somebody would "fix" it: the timezone is
	// precisely the field that gets corrected, since it was free text until
	// THE-WINDOW-SAYS-WHICH-CLOCK-IT-MEANS. With an instant stored, correcting the timezone would
	// move the printed hours; with wall time stored, it re-labels the same hours, which is what the
	// operator means by "the test ran from 9 to 18 and the label was wrong".
	//
	// CreatedAt and UpdatedAt below are the other kind, and the contrast is the point: those are
	// instants the machine recorded, RFC 3339 UTC.
	TestWindowStart *string
	TestWindowEnd   *string
	SourceIPs       []string
	Timezone        string
	ReportLocale    string
	PortalProfileID *string
	ScopeText       string
	MethodologyText string
	RetentionUntil  *string
	RetentionOwner  string

	// Optional report narrative content (migrations/0011_engagement_report_narrative.sql). Each is
	// TEXT NOT NULL DEFAULT '' at the schema level, so a writer in internal/report gates a section
	// on plain truthiness and a report never shows one of these empty.
	ReportOpeningTitle   string
	ReportOpeningText    string
	ConfidentialityText  string
	ScopeLimitationsText string
	TestTypeNotes        string
	ObjectiveText        string
	LegalNotesText       string
	ContactInfoText      string

	// ConclusionText backs the report's own mandatory "Conclusão" section (migrations/
	// 0015_engagement_conclusion.sql), unlike the eight fields above which each gate an optional
	// section. Still TEXT NOT NULL DEFAULT '': the section is mandatory, its content is not, and an
	// empty value still means "say nothing" the same way it does for every other field here.
	ConclusionText string

	// Per-engagement override of the installation's own cover/header image
	// (migrations/0014_engagement_report_images.sql). Nil means inherit the installation's own
	// default; CoverImagePath/CoverImageMime are set together and cleared together, independently of
	// HeaderImagePath/HeaderImageMime, the same either/or discipline Client.LogoPath/LogoMime already
	// establishes. HeaderImagePosition is nullable independently of HeaderImagePath: nil means "use
	// the installation's own side."
	CoverImagePath, CoverImageMime   *string
	HeaderImagePath, HeaderImageMime *string
	HeaderImagePosition              *string

	CreatedAt string
	UpdatedAt string
}

// EngagementInput is the subset of Engagement a caller supplies on create or update. It has no
// Code field: that is what makes the code's immutability structural rather than a rule a future
// UpdateEngagement change could accidentally break.
//
// UpdateEngagement overwrites every field this struct has, not just the ones a caller meant to
// change: an empty Status here is not "leave the current status alone", it is an empty string that
// the CHECK on engagement.status will reject. A partial-update HTTP handler built on this later
// must load the current Engagement and fill in every field it is not actually changing before
// calling UpdateEngagement, the same way it already has to for Client and Asset.
type EngagementInput struct {
	ClientID   string
	Title      string
	Status     domain.EngagementStatus
	LeadUserID *string
	StartsOn   *string
	EndsOn     *string
	// Wall time, not an instant: see the same two fields on Engagement above for why.
	TestWindowStart *string
	TestWindowEnd   *string
	SourceIPs       []string
	Timezone        string
	ReportLocale    string
	PortalProfileID *string
	ScopeText       string
	MethodologyText string
	RetentionUntil  *string
	RetentionOwner  string

	ReportOpeningTitle   string
	ReportOpeningText    string
	ConfidentialityText  string
	ScopeLimitationsText string
	TestTypeNotes        string
	ObjectiveText        string
	LegalNotesText       string
	ContactInfoText      string
	ConclusionText       string
}

// CreateEngagement inserts a new Engagement, assigning its immutable code server-side in the
// <YEAR>-<SEQ> format docs/prd.md section 4.3 fixes: domain.EngagementCode only formats a number,
// and the number itself comes from app_setting, keyed by year, incremented in the same transaction
// as the insert. That counter, not a count of existing rows, is what the sequence is read from,
// because a count would reuse a number after an engagement is deleted, and a reused code is
// exactly what section 4.3 rules out: the code is quoted back by the client in email and in
// contractual dispute, and two different engagements sharing one breaks that reference forever.
func (s *Store) CreateEngagement(ctx context.Context, in EngagementInput) (Engagement, error) {
	var e Engagement
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()
		seq, err := nextEngagementSeq(ctx, tx, now.Year())
		if err != nil {
			return err
		}

		status := in.Status
		if status == "" {
			status = domain.EngagementPlanning
		}
		timezone := in.Timezone
		if timezone == "" {
			timezone = "UTC"
		}
		reportLocale := in.ReportLocale
		if reportLocale == "" {
			reportLocale = "en"
		}

		e = Engagement{
			ID:              s.ids.NewULID(now),
			ClientID:        in.ClientID,
			Code:            domain.EngagementCode(now.Year(), seq),
			Title:           in.Title,
			Status:          status,
			LeadUserID:      in.LeadUserID,
			StartsOn:        in.StartsOn,
			EndsOn:          in.EndsOn,
			TestWindowStart: in.TestWindowStart,
			TestWindowEnd:   in.TestWindowEnd,
			SourceIPs:       in.SourceIPs,
			Timezone:        timezone,
			ReportLocale:    reportLocale,
			PortalProfileID: in.PortalProfileID,
			ScopeText:       in.ScopeText,
			MethodologyText: in.MethodologyText,
			RetentionUntil:  in.RetentionUntil,
			RetentionOwner:  in.RetentionOwner,

			ReportOpeningTitle:   in.ReportOpeningTitle,
			ReportOpeningText:    in.ReportOpeningText,
			ConfidentialityText:  in.ConfidentialityText,
			ScopeLimitationsText: in.ScopeLimitationsText,
			TestTypeNotes:        in.TestTypeNotes,
			ObjectiveText:        in.ObjectiveText,
			LegalNotesText:       in.LegalNotesText,
			ContactInfoText:      in.ContactInfoText,
			ConclusionText:       in.ConclusionText,

			CreatedAt: formatTime(now),
			UpdatedAt: formatTime(now),
		}

		// A lead is a member, from the first write (task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT). Before
		// this, creation wrote lead_user_id with nothing but a foreign key behind it, so a brand new
		// engagement could already be in the state that task exists to close: a lead who cannot see
		// it. Checked before the insert, not after, so an id that names nothing comes back as
		// ErrUnknownMember naming the field rather than as a raw foreign key violation.
		if e.LeadUserID != nil {
			if err := requireInternalMember(ctx, tx, *e.LeadUserID); err != nil {
				return err
			}
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO engagement (
				id, client_id, code, title, status, lead_user_id, starts_on, ends_on,
				test_window_start, test_window_end, timezone, report_locale, portal_profile_id,
				scope_text, methodology_text, retention_until, retention_owner,
				report_opening_title, report_opening_text, confidentiality_text, scope_limitations_text,
				test_type_notes, objective_text, legal_notes_text, contact_info_text, conclusion_text,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, e.ClientID, e.Code, e.Title, string(e.Status), e.LeadUserID, e.StartsOn, e.EndsOn,
			e.TestWindowStart, e.TestWindowEnd, e.Timezone, e.ReportLocale, e.PortalProfileID,
			e.ScopeText, e.MethodologyText, e.RetentionUntil, e.RetentionOwner,
			e.ReportOpeningTitle, e.ReportOpeningText, e.ConfidentialityText, e.ScopeLimitationsText,
			e.TestTypeNotes, e.ObjectiveText, e.LegalNotesText, e.ContactInfoText, e.ConclusionText,
			e.CreatedAt, e.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert engagement: %w", err)
		}

		if e.LeadUserID != nil {
			if err := insertEngagementMember(ctx, tx, e.ID, *e.LeadUserID, e.CreatedAt); err != nil {
				return err
			}
		}

		return replaceEngagementSourceIPs(ctx, tx, s, e.ID, e.SourceIPs)
	})
	if err != nil {
		return Engagement{}, fmt.Errorf("store: create engagement: %w", err)
	}
	return e, nil
}

// CloneEngagement copies sourceID's own shell -- config, narrative, source IPs, frameworks, assets,
// coverage plan, and members -- into a brand new engagement, in one transaction (task CLONE-A1: a
// recurring engagement's own starting point, not its history). finding, evidence, report, revision,
// retest, attack_chain and audit are never read here, let alone copied; bringing findings forward
// for retest is a separate action (task's own "ação B"), deliberately not this one.
//
// newTitle, non-nil and non-empty, overrides the source's own title; nil or empty falls back to the
// source's title, unchanged. actorUserID is who ExecContext records as updated_by on every copied
// coverage row, the same way SetCoverage and BulkSetCoverage already record whoever triggered them.
//
// Status resets to planning; starts_on, ends_on, test_window_start, test_window_end, retention_until
// reset to nil; retention_owner resets to "". Everything else config/narrative-shaped -- including
// all nine report narrative fields -- copies verbatim, empty string included: an engagement field
// left at ” is inheriting the installation's own default (task 2a), and copying ” as ” preserves
// that inherited state exactly, never accidentally baking in whatever the source happened to inherit
// at clone time.
//
// The clone's own data_key_enc and data_key_destroyed_at are never set: this INSERT mirrors
// CreateEngagement's own column list exactly, omitting both the same way that one always has. Every
// engagement's own encryption key is generated independently, whenever it is first actually needed
// -- copying the source's own key would mean two engagements, wrapping two entirely different sets
// of evidence, sharing one key, the opposite of "cada engajamento tem a própria" docs/security.md
// already requires.
func (s *Store) CloneEngagement(
	ctx context.Context, sourceID string, newTitle *string, actorUserID *string,
) (Engagement, error) {
	var clone Engagement
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		source, err := scanEngagement(ctx, tx, sourceID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		seq, err := nextEngagementSeq(ctx, tx, now.Year())
		if err != nil {
			return err
		}

		title := source.Title
		if newTitle != nil && *newTitle != "" {
			title = *newTitle
		}

		clone = Engagement{
			ID:              s.ids.NewULID(now),
			ClientID:        source.ClientID,
			Code:            domain.EngagementCode(now.Year(), seq),
			Title:           title,
			Status:          domain.EngagementPlanning,
			LeadUserID:      source.LeadUserID,
			Timezone:        source.Timezone,
			ReportLocale:    source.ReportLocale,
			PortalProfileID: source.PortalProfileID,
			ScopeText:       source.ScopeText,
			MethodologyText: source.MethodologyText,
			RetentionOwner:  "",

			ReportOpeningTitle:   source.ReportOpeningTitle,
			ReportOpeningText:    source.ReportOpeningText,
			ConfidentialityText:  source.ConfidentialityText,
			ScopeLimitationsText: source.ScopeLimitationsText,
			TestTypeNotes:        source.TestTypeNotes,
			ObjectiveText:        source.ObjectiveText,
			LegalNotesText:       source.LegalNotesText,
			ContactInfoText:      source.ContactInfoText,
			ConclusionText:       source.ConclusionText,

			CreatedAt: formatTime(now),
			UpdatedAt: formatTime(now),
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO engagement (
				id, client_id, code, title, status, lead_user_id, starts_on, ends_on,
				test_window_start, test_window_end, timezone, report_locale, portal_profile_id,
				scope_text, methodology_text, retention_until, retention_owner,
				report_opening_title, report_opening_text, confidentiality_text, scope_limitations_text,
				test_type_notes, objective_text, legal_notes_text, contact_info_text, conclusion_text,
				created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			clone.ID, clone.ClientID, clone.Code, clone.Title, string(clone.Status), clone.LeadUserID,
			clone.StartsOn, clone.EndsOn, clone.TestWindowStart, clone.TestWindowEnd,
			clone.Timezone, clone.ReportLocale, clone.PortalProfileID,
			clone.ScopeText, clone.MethodologyText, clone.RetentionUntil, clone.RetentionOwner,
			clone.ReportOpeningTitle, clone.ReportOpeningText, clone.ConfidentialityText, clone.ScopeLimitationsText,
			clone.TestTypeNotes, clone.ObjectiveText, clone.LegalNotesText, clone.ContactInfoText, clone.ConclusionText,
			clone.CreatedAt, clone.UpdatedAt,
		); err != nil {
			return fmt.Errorf("insert cloned engagement: %w", err)
		}

		if err := cloneEngagementSourceIPs(ctx, tx, s, sourceID, clone.ID); err != nil {
			return err
		}
		if err := cloneEngagementFrameworks(ctx, tx, sourceID, clone.ID); err != nil {
			return err
		}
		if err := cloneEngagementComplianceFrameworks(ctx, tx, sourceID, clone.ID); err != nil {
			return err
		}
		assetIDMap, err := cloneEngagementAssets(ctx, tx, s, sourceID, clone.ID, now)
		if err != nil {
			return err
		}
		if err := cloneEngagementCoverage(ctx, tx, s, sourceID, clone.ID, assetIDMap, actorUserID, now); err != nil {
			return err
		}
		if err := cloneEngagementMembers(ctx, tx, sourceID, clone.ID, now); err != nil {
			return err
		}
		// The clone is not born in a state the gate would refuse to write. A source engagement from
		// before THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT can hold a lead who is not one of its members, and
		// copying both columns verbatim would carry that breach into a row created today. The lead
		// comes along with a membership row instead, which repairs the invariant in the clone without
		// touching the source and without dropping the label somebody chose.
		if clone.LeadUserID != nil {
			if err := insertEngagementMember(ctx, tx, clone.ID, *clone.LeadUserID, formatTime(now)); err != nil {
				return err
			}
		}

		clone.SourceIPs, err = listEngagementSourceIPs(ctx, tx, clone.ID)
		return err
	})
	if err != nil {
		return Engagement{}, fmt.Errorf("store: clone engagement %s: %w", sourceID, err)
	}
	return clone, nil
}

// cloneEngagementSourceIPs copies every engagement_source_ip row of sourceID to cloneID, address and
// note both: EngagementInput/Engagement's own SourceIPs []string only ever carries the address half
// (replaceEngagementSourceIPs never writes note at all), so this reads the real table directly
// instead of going through that narrower Go-level abstraction, the one place in this function that
// touches a column no store type otherwise exposes.
func cloneEngagementSourceIPs(ctx context.Context, tx *sql.Tx, s *Store, sourceID, cloneID string) error {
	type sourceIP struct{ address, note string }
	var ips []sourceIP
	if err := func() (err error) {
		rows, err := tx.QueryContext(ctx,
			`SELECT address, note FROM engagement_source_ip WHERE engagement_id = ? ORDER BY id`, sourceID,
		)
		if err != nil {
			return fmt.Errorf("list source ips of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var ip sourceIP
			if err := rows.Scan(&ip.address, &ip.note); err != nil {
				return fmt.Errorf("scan source ip of engagement %s: %w", sourceID, err)
			}
			ips = append(ips, ip)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, ip := range ips {
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO engagement_source_ip (id, engagement_id, address, note) VALUES (?, ?, ?, ?)`,
			id, cloneID, ip.address, ip.note,
		); err != nil {
			return fmt.Errorf("insert cloned source ip: %w", err)
		}
	}
	return nil
}

// cloneEngagementFrameworks copies every engagement_framework row of sourceID to cloneID, position
// included, the same "adopted" relationship ReplaceEngagementFrameworks itself writes.
func cloneEngagementFrameworks(ctx context.Context, tx *sql.Tx, sourceID, cloneID string) error {
	type framework struct {
		id       string
		position int
	}
	var frameworks []framework
	if err := func() (err error) {
		rows, err := tx.QueryContext(ctx, `
			SELECT framework_id, position FROM engagement_framework
			WHERE engagement_id = ? ORDER BY position, framework_id`, sourceID,
		)
		if err != nil {
			return fmt.Errorf("list frameworks of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var f framework
			if err := rows.Scan(&f.id, &f.position); err != nil {
				return fmt.Errorf("scan framework of engagement %s: %w", sourceID, err)
			}
			frameworks = append(frameworks, f)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, f := range frameworks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, ?)`,
			cloneID, f.id, f.position,
		); err != nil {
			return fmt.Errorf("insert cloned framework: %w", err)
		}
	}
	return nil
}

// cloneEngagementComplianceFrameworks copies every engagement_compliance_framework row of sourceID
// to cloneID (task SELECTION-1) -- without this, cloning an engagement with LGPD or GDPR opted in
// would silently drop that choice, the clone reading back as "only NIST" (the always-implicit
// baseline, GetEnabledComplianceFrameworks' own doc comment) even though the source had opted into
// more. No position column here, unlike cloneEngagementFrameworks: engagement_compliance_framework
// is an unordered set, not an ordered adoption list.
func cloneEngagementComplianceFrameworks(ctx context.Context, tx *sql.Tx, sourceID, cloneID string) error {
	var frameworks []string
	if err := func() (err error) {
		rows, err := tx.QueryContext(ctx,
			`SELECT framework FROM engagement_compliance_framework WHERE engagement_id = ? ORDER BY framework`, sourceID,
		)
		if err != nil {
			return fmt.Errorf("list compliance frameworks of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var f string
			if err := rows.Scan(&f); err != nil {
				return fmt.Errorf("scan compliance framework of engagement %s: %w", sourceID, err)
			}
			frameworks = append(frameworks, f)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	for _, f := range frameworks {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO engagement_compliance_framework (engagement_id, framework) VALUES (?, ?)`,
			cloneID, f,
		); err != nil {
			return fmt.Errorf("insert cloned compliance framework: %w", err)
		}
	}
	return nil
}

// cloneEngagementAssets copies every asset row of sourceID to cloneID under a brand new id each --
// an asset is content this engagement itself owns, not a shared reference the way a framework is --
// and returns the old-id-to-new-id map cloneEngagementCoverage needs to remap coverage.asset_id.
func cloneEngagementAssets(
	ctx context.Context, tx *sql.Tx, s *Store, sourceID, cloneID string, now time.Time,
) (map[string]string, error) {
	type asset struct {
		id, name, kind, kindOther, testType, scopeText string
		position                                       int
	}
	var assets []asset
	if err := func() (err error) {
		rows, err := tx.QueryContext(ctx, `
			SELECT id, name, kind, kind_other, test_type, scope_text, position
			FROM asset WHERE engagement_id = ? ORDER BY position, id`, sourceID,
		)
		if err != nil {
			return fmt.Errorf("list assets of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var a asset
			if err := rows.Scan(&a.id, &a.name, &a.kind, &a.kindOther, &a.testType, &a.scopeText, &a.position); err != nil {
				return fmt.Errorf("scan asset of engagement %s: %w", sourceID, err)
			}
			assets = append(assets, a)
		}
		return rows.Err()
	}(); err != nil {
		return nil, err
	}

	assetIDMap := make(map[string]string, len(assets))
	nowStr := formatTime(now)
	for _, a := range assets {
		newID := s.ids.NewULID(now)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO asset (
				id, engagement_id, name, kind, kind_other, test_type, scope_text, position, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, cloneID, a.name, a.kind, a.kindOther, a.testType, a.scopeText, a.position, nowStr, nowStr,
		); err != nil {
			return nil, fmt.Errorf("insert cloned asset: %w", err)
		}
		assetIDMap[a.id] = newID
	}
	return assetIDMap, nil
}

// cloneEngagementCoverage copies every coverage row of sourceID to cloneID under a new id, asset_id
// remapped through assetIDMap, test_case_id unchanged (test_case is catalogue content, never
// per-engagement). Task CLONE-A1's own three-way rule: a tested_* result resets to not_tested,
// origin default, no reason -- it is a test outcome, and the clone has not been tested yet;
// not_applicable is preserved exactly (status, origin, reason) -- it is a scope decision, not a
// result, and the clone's own scope is identical to the source's; a source row already at
// not_tested is copied as not_tested, origin forced to default and reason cleared regardless of what
// origin/reason it had, since forcing origin to default is exactly what turns it back into "nobody
// has deliberately touched this yet," and a leftover reason on a default-origin row would misstate
// that. This keeps every written row inside the schema's own CHECK (origin='default' OR status NOT
// IN ('not_tested','not_applicable') OR reason<>”): origin is 'default' in every reset case, and
// the preserved not_applicable case already satisfied the CHECK on the source row it is copied from.
func cloneEngagementCoverage(
	ctx context.Context, tx *sql.Tx, s *Store, sourceID, cloneID string,
	assetIDMap map[string]string, actorUserID *string, now time.Time,
) error {
	type coverageRow struct {
		assetID, testCaseID, status, reason, origin string
	}
	var rows []coverageRow
	if err := func() (err error) {
		result, err := tx.QueryContext(ctx, `
			SELECT asset_id, test_case_id, status, reason, origin FROM coverage WHERE engagement_id = ?`,
			sourceID,
		)
		if err != nil {
			return fmt.Errorf("list coverage of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, result.Close()) }()
		for result.Next() {
			var c coverageRow
			if err := result.Scan(&c.assetID, &c.testCaseID, &c.status, &c.reason, &c.origin); err != nil {
				return fmt.Errorf("scan coverage of engagement %s: %w", sourceID, err)
			}
			rows = append(rows, c)
		}
		return result.Err()
	}(); err != nil {
		return err
	}

	nowStr := formatTime(now)
	for _, c := range rows {
		newAssetID, ok := assetIDMap[c.assetID]
		if !ok {
			return fmt.Errorf("clone coverage: asset %s of engagement %s not found among cloned assets", c.assetID, sourceID)
		}

		status, reason, origin := c.status, c.reason, c.origin
		switch domain.CoverageStatus(c.status) {
		case domain.CoverageTestedNoFinding, domain.CoverageTestedWithFinding, domain.CoverageNotTested:
			status, reason, origin = string(domain.CoverageNotTested), "", string(CoverageOriginDefault)
		case domain.CoverageNotApplicable:
			// Preserved verbatim: status, reason and origin already hold the source's own values.
		}

		newID := s.ids.NewULID(now)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO coverage (id, engagement_id, asset_id, test_case_id, status, reason, origin, updated_by, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, cloneID, newAssetID, c.testCaseID, status, reason, origin, actorUserID, nowStr,
		); err != nil {
			return fmt.Errorf("insert cloned coverage: %w", err)
		}
	}
	return nil
}

// cloneEngagementMembers copies every engagement_member row of sourceID to cloneID, added_at reset
// to now: membership itself, not when it started, is what the clone needs to preserve, the same
// pentesters who could see the source engagement able to see its clone from the moment it exists.
func cloneEngagementMembers(ctx context.Context, tx *sql.Tx, sourceID, cloneID string, now time.Time) error {
	var userIDs []string
	if err := func() (err error) {
		rows, err := tx.QueryContext(ctx, `SELECT user_id FROM engagement_member WHERE engagement_id = ?`, sourceID)
		if err != nil {
			return fmt.Errorf("list members of engagement %s: %w", sourceID, err)
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var userID string
			if err := rows.Scan(&userID); err != nil {
				return fmt.Errorf("scan member of engagement %s: %w", sourceID, err)
			}
			userIDs = append(userIDs, userID)
		}
		return rows.Err()
	}(); err != nil {
		return err
	}

	nowStr := formatTime(now)
	for _, userID := range userIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO engagement_member (engagement_id, user_id, added_at) VALUES (?, ?, ?)`,
			cloneID, userID, nowStr,
		); err != nil {
			return fmt.Errorf("insert cloned member: %w", err)
		}
	}
	return nil
}

// nextEngagementSeq returns the next, never-reused sequence number for engagements created in
// year, reading and then advancing a counter kept in app_setting under the key
// "engagement_seq:<year>". Starting it at 1 when the key does not exist yet, rather than treating
// a missing row as an error, is what makes the first engagement of a new year need no separate
// provisioning step.
func nextEngagementSeq(ctx context.Context, tx *sql.Tx, year int) (int, error) {
	key := fmt.Sprintf("engagement_seq:%04d", year)

	var current sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, key).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read engagement sequence for %d: %w", year, err)
	}

	seq := 1
	if current.Valid {
		n, err := strconv.Atoi(current.String)
		if err != nil {
			return 0, fmt.Errorf("engagement sequence for %d is corrupt: %q is not an integer", year, current.String)
		}
		seq = n + 1
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, strconv.Itoa(seq), formatTime(time.Now().UTC()),
	)
	if err != nil {
		return 0, fmt.Errorf("advance engagement sequence for %d: %w", year, err)
	}
	return seq, nil
}

// replaceEngagementSourceIPs deletes engagementID's existing engagement_source_ip rows and inserts
// addresses in their place. source_ips has no dedicated API resource of its own: it is a plain
// array field of Engagement and EngagementInput, replaced wholesale on every create and update, the
// same way ReplaceClientContacts replaces its list.
func replaceEngagementSourceIPs(ctx context.Context, tx *sql.Tx, s *Store, engagementID string, addresses []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM engagement_source_ip WHERE engagement_id = ?`, engagementID); err != nil {
		return fmt.Errorf("clear source ips of engagement %s: %w", engagementID, err)
	}
	for _, addr := range addresses {
		id := s.ids.NewULID(time.Now().UTC())
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO engagement_source_ip (id, engagement_id, address) VALUES (?, ?, ?)`,
			id, engagementID, addr,
		); err != nil {
			return fmt.Errorf("insert source ip of engagement %s: %w", engagementID, err)
		}
	}
	return nil
}

// listEngagementSourceIPs returns the addresses recorded for engagementID, in insertion order.
func listEngagementSourceIPs(ctx context.Context, q querier, engagementID string) (addrs []string, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT address FROM engagement_source_ip WHERE engagement_id = ? ORDER BY id`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("list source ips of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var addr string
		if err := rows.Scan(&addr); err != nil {
			return nil, fmt.Errorf("list source ips of engagement %s: %w", engagementID, err)
		}
		addrs = append(addrs, addr)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list source ips of engagement %s: %w", engagementID, err)
	}
	return addrs, nil
}

// GetEngagement returns the Engagement identified by id, or ErrNotFound. An Engagement is itself
// the scope root for everything beneath it, so unlike Asset it needs no separate scope parameter.
func (s *Store) GetEngagement(ctx context.Context, id string) (Engagement, error) {
	e, err := scanEngagement(ctx, s.db, id)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: get engagement %s: %w", id, err)
	}
	return e, nil
}

// IsEngagementMember reports whether userID is a member of engagementID.
// docs/security.md section 3.4: "vínculo de pentester a engajamento define visibilidade dentro da
// superfície interna." A caller enforcing that rule for a pentester -- never for an admin, who is
// not membership restricted -- must show the identical "not found" response whether this returns
// false or the engagement does not exist at all; that indistinguishability, not this function
// alone, is what keeps a non-member from learning an engagement exists.
func (s *Store) IsEngagementMember(ctx context.Context, engagementID, userID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(SELECT 1 FROM engagement_member WHERE engagement_id = ? AND user_id = ?)`,
		engagementID, userID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("store: is engagement member: %w", err)
	}
	return exists, nil
}

// EngagementMember is one pentester's assignment to an Engagement -- what scopes their visibility
// inside the internal surface, per docs/security.md section 3.4. DisplayName is denormalised from
// user_account via join, matching api/openapi.yaml's EngagementMember schema, the same reason
// coverage.go's Coverage carries TestCaseCode and finding.go's list responses carry their own joins.
//
// DeactivatedAt is denormalised from the same join, and travels with the row rather than being
// crossed against a separate account list by the caller (task
// THE-ROSTER-SAYS-WHO-CANNOT-WORK-ANY-MORE): a list that labels a member from a second response
// can show the wrong label, or none, depending on which request landed first, which is
// docs/stale-write-inventory.md's own family of defect.
//
// It is deactivated_at and not is_active on purpose, and ADR 0025 has the measurement: is_active =
// 0 has three producers, and two of them -- an invited account before CompleteEnrollment, and a
// lost device after ResetSecondFactor -- are the ordinary path, so labelling on it would call a
// new hire deactivated. nil means no administrator withdrew this account's access.
type EngagementMember struct {
	UserID        string
	DisplayName   string
	DeactivatedAt *string
	AddedAt       string
}

// ErrUnknownMember means SetEngagementMembers was asked to assign a userID that does not name an
// internal account: either the id does not exist at all, or it names a portal (client) account.
// Only internal accounts can hold an internal-surface session in the first place, so a portal
// account "assigned" to an engagement could never do anything with that assignment except sit
// in the table as a confusing, meaningless row.
//
// Whether the account is active is deliberately not part of this, and requireInternalMember's
// own comment has the reason: an invited account is inactive until its owner enrolls, and an
// admin has to be able to put that person on an engagement before then.
var ErrUnknownMember = errors.New("store: not an internal account")

// ErrLeadNotMember means a write was asked to leave an engagement with a lead who is not one of its
// members (task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT). lead_user_id is a label and engagement_member is
// what grants visibility, so the two disagreeing produced the state that started that task: an
// engagement whose own lead could not see it.
var ErrLeadNotMember = errors.New("store: the lead is not one of the members")

// ErrLeadRemoved means a membership write would drop the current lead from the engagement without
// naming another. Distinct from ErrLeadNotMember because the repair is different: that one is a bad
// pairing in one request, this one is losing a lead by removing a person, and the caller is asked
// for the new lead rather than told the old pairing is wrong.
var ErrLeadRemoved = errors.New("store: removing the lead without naming another")

// requireInternalMember is the one definition of who may hold a membership row, shared by every path
// that writes one: ErrUnknownMember for an id that is not an internal account. Only internal
// accounts hold an internal-surface session, so a portal account "assigned" to an engagement could
// never do anything with the assignment except sit in the table.
//
// is_active is deliberately not part of it, though ErrUnknownMember's own comment and the API's
// refusal message both say "active" (task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT measured the difference
// and left the rule alone). CreateInternalAccount writes is_active = 0 on purpose -- an invited
// account activates at CompleteEnrollment, when its owner sets a password and TOTP -- so requiring
// active here would mean an admin cannot put a newly invited pentester on an engagement until that
// person has enrolled. Assigning ahead of enrollment is the ordinary way a team is set up, and the
// row grants nothing until the account can sign in anyway.
func requireInternalMember(ctx context.Context, tx *sql.Tx, userID string) error {
	var kind string
	err := tx.QueryRowContext(ctx, `SELECT kind FROM user_account WHERE id = ?`, userID).Scan(&kind)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: %s", ErrUnknownMember, userID)
		}
		return fmt.Errorf("check member %s: %w", userID, err)
	}
	if kind != "internal" {
		return fmt.Errorf("%w: %s", ErrUnknownMember, userID)
	}
	return nil
}

// insertEngagementMember adds one membership row, ignoring a row that is already there: the callers
// that use it are adding the lead beside a list that may already name them.
func insertEngagementMember(ctx context.Context, tx *sql.Tx, engagementID, userID, now string) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO engagement_member (engagement_id, user_id, added_at) VALUES (?, ?, ?)`,
		engagementID, userID, now,
	); err != nil {
		return fmt.Errorf("insert member %s of engagement %s: %w", userID, engagementID, err)
	}
	return nil
}

// ListEngagementMembers returns every pentester assigned to engagementID, oldest assignment first.
func (s *Store) ListEngagementMembers(ctx context.Context, engagementID string) (members []EngagementMember, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT em.user_id, u.display_name, u.deactivated_at, em.added_at
		FROM engagement_member em JOIN user_account u ON u.id = em.user_id
		WHERE em.engagement_id = ?
		ORDER BY em.added_at, em.user_id`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("store: list members of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var m EngagementMember
		if err := rows.Scan(&m.UserID, &m.DisplayName, &m.DeactivatedAt, &m.AddedAt); err != nil {
			return nil, fmt.Errorf("store: list members of engagement %s: %w", engagementID, err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list members of engagement %s: %w", engagementID, err)
	}
	return members, nil
}

// SetEngagementMembers replaces engagementID's entire membership list with userIDs, matching the
// API's PUT-the-whole-list semantics: the old set is deleted and the new set inserted in the same
// transaction, so a caller never observes a partial list -- ReplaceClientContacts follows the same
// pattern for the same reason. Duplicate ids in userIDs are collapsed rather than refused: the
// caller's intent ("these people should be members") is unambiguous either way, and there is no
// meaningful difference between naming someone once and naming them twice.
//
// It also writes lead_user_id, in the same transaction, and that is the point rather than a
// convenience (task THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT): the invariant "a lead is always a member" is
// held by there being one writer of both columns. Creation is the only other path that writes the
// lead, and it writes the membership row with it.
//
// leadUserID is the whole lead, not a patch: nil leaves the engagement with none, the same
// replace-everything semantics userIDs already has. Two refusals guard it. A lead who is not in
// userIDs is ErrLeadNotMember, the pairing this task exists to make impossible. Dropping the
// engagement's current lead out of userIDs while naming no replacement is ErrLeadRemoved, which is
// not the same mistake: the caller is losing a lead by unchecking a person, and what they need is to
// be asked who the new one is. Clearing the lead of someone who stays a member is neither, and is
// allowed: it is the one gesture that means "this engagement has no lead".
//
// It returns ErrNotFound if engagementID does not name an existing Engagement, or ErrUnknownMember
// naming the first offending id if any entry in userIDs is not an internal account.
func (s *Store) SetEngagementMembers(
	ctx context.Context, engagementID string, userIDs []string, leadUserID *string,
) ([]EngagementMember, error) {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var currentLead *string
		err := tx.QueryRowContext(ctx, `SELECT lead_user_id FROM engagement WHERE id = ?`, engagementID).
			Scan(&currentLead)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("read engagement %s: %w", engagementID, err)
		}

		deduped := make([]string, 0, len(userIDs))
		seen := make(map[string]bool, len(userIDs))
		for _, userID := range userIDs {
			if !seen[userID] {
				seen[userID] = true
				deduped = append(deduped, userID)
			}
		}

		for _, userID := range deduped {
			if err := requireInternalMember(ctx, tx, userID); err != nil {
				return err
			}
		}
		if leadUserID != nil && !seen[*leadUserID] {
			return fmt.Errorf("%w: %s", ErrLeadNotMember, *leadUserID)
		}
		if leadUserID == nil && currentLead != nil && !seen[*currentLead] {
			return fmt.Errorf("%w: %s", ErrLeadRemoved, *currentLead)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM engagement_member WHERE engagement_id = ?`, engagementID); err != nil {
			return fmt.Errorf("clear members of engagement %s: %w", engagementID, err)
		}

		now := formatTime(time.Now().UTC())
		for _, userID := range deduped {
			if err := insertEngagementMember(ctx, tx, engagementID, userID, now); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE engagement SET lead_user_id = ?, updated_at = ? WHERE id = ?`,
			leadUserID, now, engagementID,
		); err != nil {
			return fmt.Errorf("set lead of engagement %s: %w", engagementID, err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: set members of engagement %s: %w", engagementID, err)
	}
	return s.ListEngagementMembers(ctx, engagementID)
}

func scanEngagement(ctx context.Context, q querier, id string) (Engagement, error) {
	var e Engagement
	var status string
	err := q.QueryRowContext(ctx, `
		SELECT id, client_id, code, title, status, lead_user_id, starts_on, ends_on,
		       test_window_start, test_window_end, timezone, report_locale, portal_profile_id,
		       scope_text, methodology_text, retention_until, retention_owner,
		       report_opening_title, report_opening_text, confidentiality_text, scope_limitations_text,
		       test_type_notes, objective_text, legal_notes_text, contact_info_text, conclusion_text,
		       cover_image_path, cover_image_mime, header_image_path, header_image_mime, header_image_position,
		       created_at, updated_at
		FROM engagement WHERE id = ?`, id,
	).Scan(
		&e.ID, &e.ClientID, &e.Code, &e.Title, &status, &e.LeadUserID, &e.StartsOn, &e.EndsOn,
		&e.TestWindowStart, &e.TestWindowEnd, &e.Timezone, &e.ReportLocale, &e.PortalProfileID,
		&e.ScopeText, &e.MethodologyText, &e.RetentionUntil, &e.RetentionOwner,
		&e.ReportOpeningTitle, &e.ReportOpeningText, &e.ConfidentialityText, &e.ScopeLimitationsText,
		&e.TestTypeNotes, &e.ObjectiveText, &e.LegalNotesText, &e.ContactInfoText, &e.ConclusionText,
		&e.CoverImagePath, &e.CoverImageMime, &e.HeaderImagePath, &e.HeaderImageMime, &e.HeaderImagePosition,
		&e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		return Engagement{}, wrapNotFound(err)
	}
	e.Status = domain.EngagementStatus(status)

	e.SourceIPs, err = listEngagementSourceIPs(ctx, q, id)
	if err != nil {
		return Engagement{}, err
	}
	return e, nil
}

// EngagementFilter narrows ListEngagements. A zero value matches every Engagement.
type EngagementFilter struct {
	ClientID string
	Status   domain.EngagementStatus
	// MemberUserID, when set, restricts the result to engagements that user is a member of --
	// docs/security.md section 3.4's "vínculo de pentester a engajamento define visibilidade":
	// internal/httpapi passes the current actor's id here for a pentester, and leaves it empty for
	// an admin, who is not membership restricted.
	MemberUserID string
}

// EngagementListItem is one row of ListEngagements: the Engagement plus finding counters computed
// for the current page only (task UI-05a). GetEngagement and the canonical Engagement type are
// untouched by this -- a listing-only concept of "how many findings" has no business polluting the
// type every other engagement-reading path uses.
type EngagementListItem struct {
	Engagement
	// FindingCount is the engagement's total finding count, zero when it has none.
	FindingCount int
	// SeverityCounts always carries all five domain.Severity keys, zero where the engagement has no
	// finding of that severity.
	SeverityCounts map[domain.Severity]int
	// LastActivityAt is COALESCE(MAX(finding.updated_at), engagement.updated_at): the most recent
	// finding activity, or the engagement's own updated_at when it has no finding yet. Never empty.
	LastActivityAt string
}

// ListEngagements returns Engagements matching filter, ordered by id -- a ULID, so this is also
// creation order -- starting strictly after the id named by after, up to limit rows. after empty
// means "from the start"; this is the keyset shape internal/httpapi/page.go's Paginate expects,
// including that a caller wanting page detection passes limit one larger than the page size it
// actually wants to show.
//
// Finding counters are read in one aggregated query restricted to the ids this page already
// selected -- never a query against the finding table at large -- so a pentester's counters can
// only ever reflect engagements docs/security.md section 3.4 already lets them see.
func (s *Store) ListEngagements(
	ctx context.Context, filter EngagementFilter, after string, limit int,
) ([]EngagementListItem, error) {
	ids, err := listEngagementIDs(ctx, s.db, filter, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list engagements: %w", err)
	}

	items := make([]EngagementListItem, 0, len(ids))
	for _, id := range ids {
		e, err := scanEngagement(ctx, s.db, id)
		if err != nil {
			return nil, fmt.Errorf("store: list engagements: %w", err)
		}
		items = append(items, EngagementListItem{Engagement: e})
	}

	tallies, err := findingTalliesByEngagement(ctx, s.db, ids)
	if err != nil {
		return nil, fmt.Errorf("store: list engagements: %w", err)
	}
	for i := range items {
		if t, ok := tallies[items[i].ID]; ok {
			items[i].FindingCount = t.total
			items[i].SeverityCounts = t.bySeverity
			items[i].LastActivityAt = t.lastActivityAt
			continue
		}
		items[i].SeverityCounts = zeroSeverityCounts()
		items[i].LastActivityAt = items[i].UpdatedAt
	}
	return items, nil
}

// engagementTally is one engagement's worth of findingTalliesByEngagement's result.
type engagementTally struct {
	total          int
	bySeverity     map[domain.Severity]int
	lastActivityAt string
}

// zeroSeverityCounts returns a map with all five domain.Severity keys set to zero, the shape
// api/openapi.yaml's SeverityCounts commits every item of GET /engagements to regardless of
// whether the engagement has any finding at all.
func zeroSeverityCounts() map[domain.Severity]int {
	return map[domain.Severity]int{
		domain.SeverityCritical: 0, domain.SeverityHigh: 0, domain.SeverityMedium: 0,
		domain.SeverityLow: 0, domain.SeverityInfo: 0,
	}
}

// findingTalliesByEngagement runs the one aggregated query ListEngagements needs for a whole page:
// grouped by (engagement_id, severity), the index idx_finding_engagement_sev (engagement_id,
// severity) already supports, so this is never an N+1 against finding regardless of page size. An
// engagement absent from the result has no finding at all; ListEngagements fills its zeros in
// separately, since a GROUP BY produces no row for that case.
func findingTalliesByEngagement(
	ctx context.Context, q querier, engagementIDs []string,
) (tallies map[string]engagementTally, err error) {
	tallies = make(map[string]engagementTally, len(engagementIDs))
	if len(engagementIDs) == 0 {
		return tallies, nil
	}

	placeholders := make([]string, len(engagementIDs))
	args := make([]any, len(engagementIDs))
	for i, id := range engagementIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
		SELECT engagement_id, severity, COUNT(*), MAX(updated_at)
		FROM finding
		WHERE engagement_id IN (%s)
		GROUP BY engagement_id, severity`, strings.Join(placeholders, ","))

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()

	for rows.Next() {
		var engagementID, severity, lastUpdated string
		var count int
		if err := rows.Scan(&engagementID, &severity, &count, &lastUpdated); err != nil {
			return nil, err
		}
		t, ok := tallies[engagementID]
		if !ok {
			t = engagementTally{bySeverity: zeroSeverityCounts()}
		}
		t.total += count
		t.bySeverity[domain.Severity(severity)] = count
		if lastUpdated > t.lastActivityAt {
			t.lastActivityAt = lastUpdated
		}
		tallies[engagementID] = t
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tallies, nil
}

// listEngagementIDs returns the ids of every Engagement matching filter, in the same order
// ListEngagements presents them in. Selecting ids first and hydrating each full Engagement
// afterward, through scanEngagement, is what lets GetEngagement and ListEngagements share one
// definition of "what an Engagement row looks like" instead of two column lists drifting apart.
func listEngagementIDs(ctx context.Context, q querier, filter EngagementFilter, after string, limit int) (ids []string, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id FROM engagement
		WHERE (? = '' OR client_id = ?)
		  AND (? = '' OR status = ?)
		  AND (? = '' OR id > ?)
		  AND (? = '' OR EXISTS (
		        SELECT 1 FROM engagement_member em
		        WHERE em.engagement_id = engagement.id AND em.user_id = ?
		      ))
		ORDER BY id
		LIMIT ?`,
		filter.ClientID, filter.ClientID,
		string(filter.Status), string(filter.Status),
		after, after,
		filter.MemberUserID, filter.MemberUserID,
		limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// UpdateEngagement overwrites the editable fields of the Engagement identified by id. code is not
// among them: EngagementInput has no Code field, so there is no value this function could put in
// the SET clause even if it wanted to.
//
// lead_user_id is not among them either, and that is the whole mechanism of
// THE-ENGAGEMENT-SAYS-WHO-IS-ON-IT rather than an omission. The invariant "a lead is always a
// member" is held by one writer owning both columns, and that writer is SetEngagementMembers;
// creation is the only other path, and it writes the membership row with the lead. EngagementInput
// still carries LeadUserID because creation reads it, and this function ignores it on purpose: a
// second writer is how an invariant dies.
func (s *Store) UpdateEngagement(ctx context.Context, id string, in EngagementInput) (Engagement, error) {
	var e Engagement
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE engagement SET
				client_id = ?, title = ?, status = ?, starts_on = ?, ends_on = ?,
				test_window_start = ?, test_window_end = ?, timezone = ?, report_locale = ?,
				portal_profile_id = ?, scope_text = ?, methodology_text = ?, retention_until = ?,
				retention_owner = ?,
				report_opening_title = ?, report_opening_text = ?, confidentiality_text = ?,
				scope_limitations_text = ?, test_type_notes = ?, objective_text = ?,
				legal_notes_text = ?, contact_info_text = ?, conclusion_text = ?,
				updated_at = ?
			WHERE id = ?`,
			in.ClientID, in.Title, string(in.Status), in.StartsOn, in.EndsOn,
			in.TestWindowStart, in.TestWindowEnd, in.Timezone, in.ReportLocale, in.PortalProfileID,
			in.ScopeText, in.MethodologyText, in.RetentionUntil, in.RetentionOwner,
			in.ReportOpeningTitle, in.ReportOpeningText, in.ConfidentialityText, in.ScopeLimitationsText,
			in.TestTypeNotes, in.ObjectiveText, in.LegalNotesText, in.ContactInfoText, in.ConclusionText,
			formatTime(time.Now().UTC()), id,
		)
		if err != nil {
			return fmt.Errorf("update engagement: %w", err)
		}
		if err := requireRowsAffected(result); err != nil {
			return fmt.Errorf("update engagement: %w", err)
		}

		if err := replaceEngagementSourceIPs(ctx, tx, s, id, in.SourceIPs); err != nil {
			return err
		}

		e, err = scanEngagement(ctx, tx, id)
		return err
	})
	if err != nil {
		return Engagement{}, fmt.Errorf("store: update engagement %s: %w", id, err)
	}
	return e, nil
}

// engagementImageFilePath joins root and the storage path Set{Engagement}{Cover,Header}Image
// assigns: a bare ULID, no extension -- the same discipline installationImageFilePath and
// clientLogoFilePath already follow (docs/security.md section 5 step 7).
func engagementImageFilePath(root, storagePath string) string {
	return filepath.Join(root, storagePath)
}

// SetEngagementCoverImage replaces engagementID's own cover-image override with ingested's bytes --
// already run through evidence.Ingest by the caller -- stored unencrypted under root, the same
// "not confidential pentest material" reasoning SetCoverImage's own doc comment gives for the
// installation-wide image this one overrides. Any previous override file is removed only after the
// new one is safely written and the row updated, so a failed upload never leaves the engagement
// without the override it had before.
func (s *Store) SetEngagementCoverImage(ctx context.Context, engagementID string, ingested *evidence.Result, root string) (Engagement, error) {
	previous, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: set cover image of engagement %s: %w", engagementID, err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := engagementImageFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return Engagement{}, fmt.Errorf("store: set cover image of engagement %s: create image directory: %w", engagementID, err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return Engagement{}, fmt.Errorf("store: set cover image of engagement %s: write image file: %w", engagementID, err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET cover_image_path = ?, cover_image_mime = ?, updated_at = ? WHERE id = ?`,
		id, ingested.MIME, now, engagementID,
	); err != nil {
		_ = os.Remove(fullPath)
		return Engagement{}, fmt.Errorf("store: set cover image of engagement %s: %w", engagementID, err)
	}

	if previous.CoverImagePath != nil {
		_ = os.Remove(engagementImageFilePath(root, *previous.CoverImagePath))
	}
	return s.GetEngagement(ctx, engagementID)
}

// DeleteEngagementCoverImage removes engagementID's own cover-image override file and clears
// cover_image_path and cover_image_mime, reverting the engagement to the installation's own default.
// Not an error when there is no override; there is simply nothing to do.
func (s *Store) DeleteEngagementCoverImage(ctx context.Context, engagementID, root string) (Engagement, error) {
	e, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: delete cover image of engagement %s: %w", engagementID, err)
	}
	if e.CoverImagePath == nil {
		return e, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET cover_image_path = NULL, cover_image_mime = NULL, updated_at = ? WHERE id = ?`,
		now, engagementID,
	); err != nil {
		return Engagement{}, fmt.Errorf("store: delete cover image of engagement %s: %w", engagementID, err)
	}

	if err := os.Remove(engagementImageFilePath(root, *e.CoverImagePath)); err != nil && !os.IsNotExist(err) {
		return Engagement{}, fmt.Errorf("store: delete cover image of engagement %s: remove file: %w", engagementID, err)
	}
	return s.GetEngagement(ctx, engagementID)
}

// ErrNoEngagementCoverImage means engagementID has no cover-image override stored: CoverImagePath
// is nil. Distinct from "the installation itself has no cover image either" -- ReadEngagementCoverImage
// does not resolve the fallback, internal/report's own loader does (Part C3).
var ErrNoEngagementCoverImage = errors.New("store: engagement has no cover image override")

// ReadEngagementCoverImage returns the raw bytes and detected MIME type of engagementID's own
// stored cover-image override, or ErrNoEngagementCoverImage if there is none.
func (s *Store) ReadEngagementCoverImage(ctx context.Context, engagementID, root string) (data []byte, mime string, err error) {
	e, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return nil, "", fmt.Errorf("store: read cover image of engagement %s: %w", engagementID, err)
	}
	if e.CoverImagePath == nil {
		return nil, "", fmt.Errorf("store: read cover image of engagement %s: %w", engagementID, ErrNoEngagementCoverImage)
	}

	data, err = os.ReadFile(engagementImageFilePath(root, *e.CoverImagePath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read cover image of engagement %s: %w", engagementID, err)
	}
	return data, *e.CoverImageMime, nil
}

// SetEngagementHeaderImage replaces engagementID's own header-image override with ingested's
// bytes, independently of the cover-image override: the two share no column.
func (s *Store) SetEngagementHeaderImage(ctx context.Context, engagementID string, ingested *evidence.Result, root string) (Engagement, error) {
	previous, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: set header image of engagement %s: %w", engagementID, err)
	}

	id := s.ids.NewULID(time.Now().UTC())
	fullPath := engagementImageFilePath(root, id)
	if err := os.MkdirAll(root, privateDirMode); err != nil {
		return Engagement{}, fmt.Errorf("store: set header image of engagement %s: create image directory: %w", engagementID, err)
	}
	if err := os.WriteFile(fullPath, ingested.Data, privateFileMode); err != nil {
		return Engagement{}, fmt.Errorf("store: set header image of engagement %s: write image file: %w", engagementID, err)
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET header_image_path = ?, header_image_mime = ?, updated_at = ? WHERE id = ?`,
		id, ingested.MIME, now, engagementID,
	); err != nil {
		_ = os.Remove(fullPath)
		return Engagement{}, fmt.Errorf("store: set header image of engagement %s: %w", engagementID, err)
	}

	if previous.HeaderImagePath != nil {
		_ = os.Remove(engagementImageFilePath(root, *previous.HeaderImagePath))
	}
	return s.GetEngagement(ctx, engagementID)
}

// DeleteEngagementHeaderImage removes engagementID's own header-image override file and clears
// header_image_path and header_image_mime, reverting to the installation's own default. Not an
// error when there is no override.
func (s *Store) DeleteEngagementHeaderImage(ctx context.Context, engagementID, root string) (Engagement, error) {
	e, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: delete header image of engagement %s: %w", engagementID, err)
	}
	if e.HeaderImagePath == nil {
		return e, nil
	}

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET header_image_path = NULL, header_image_mime = NULL, updated_at = ? WHERE id = ?`,
		now, engagementID,
	); err != nil {
		return Engagement{}, fmt.Errorf("store: delete header image of engagement %s: %w", engagementID, err)
	}

	if err := os.Remove(engagementImageFilePath(root, *e.HeaderImagePath)); err != nil && !os.IsNotExist(err) {
		return Engagement{}, fmt.Errorf("store: delete header image of engagement %s: remove file: %w", engagementID, err)
	}
	return s.GetEngagement(ctx, engagementID)
}

// ErrNoEngagementHeaderImage means engagementID has no header-image override stored:
// HeaderImagePath is nil.
var ErrNoEngagementHeaderImage = errors.New("store: engagement has no header image override")

// ReadEngagementHeaderImage returns the raw bytes and detected MIME type of engagementID's own
// stored header-image override, or ErrNoEngagementHeaderImage if there is none.
func (s *Store) ReadEngagementHeaderImage(ctx context.Context, engagementID, root string) (data []byte, mime string, err error) {
	e, err := s.GetEngagement(ctx, engagementID)
	if err != nil {
		return nil, "", fmt.Errorf("store: read header image of engagement %s: %w", engagementID, err)
	}
	if e.HeaderImagePath == nil {
		return nil, "", fmt.Errorf("store: read header image of engagement %s: %w", engagementID, ErrNoEngagementHeaderImage)
	}

	data, err = os.ReadFile(engagementImageFilePath(root, *e.HeaderImagePath))
	if err != nil {
		return nil, "", fmt.Errorf("store: read header image of engagement %s: %w", engagementID, err)
	}
	return data, *e.HeaderImageMime, nil
}

// SetEngagementHeaderImagePosition updates engagementID's own header-image side override. position
// nil clears the override back to "inherit the installation's own side"; a non-nil value must be
// "left" or "right", refused otherwise before it ever reaches the database as an opaque
// constraint-violation error.
func (s *Store) SetEngagementHeaderImagePosition(ctx context.Context, engagementID string, position *string) (Engagement, error) {
	if position != nil && *position != "left" && *position != "right" {
		return Engagement{}, fmt.Errorf("store: set header image position of engagement %s: %w", engagementID, ErrInvalidHeaderImagePosition)
	}
	now := formatTime(time.Now().UTC())
	result, err := s.db.ExecContext(ctx,
		`UPDATE engagement SET header_image_position = ?, updated_at = ? WHERE id = ?`,
		position, now, engagementID,
	)
	if err != nil {
		return Engagement{}, fmt.Errorf("store: set header image position of engagement %s: %w", engagementID, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return Engagement{}, fmt.Errorf("store: set header image position of engagement %s: %w", engagementID, err)
	}
	return s.GetEngagement(ctx, engagementID)
}

// DeleteEngagement removes the Engagement identified by id. Every table that hangs off an
// engagement -- asset, coverage, finding and its revisions, evidence, generated reports, attack
// chains, source ips, members -- is declared ON DELETE CASCADE from engagement_id, so a single
// DELETE here is what removes the whole content tree; there is no application-level fan-out to get
// wrong or forget a table from.
func (s *Store) DeleteEngagement(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM engagement WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete engagement %s: %w", id, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return fmt.Errorf("store: delete engagement %s: %w", id, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Asset
// ---------------------------------------------------------------------------

// Asset is one test target within an Engagement.
type Asset struct {
	ID           string
	EngagementID string
	Name         string
	Kind         domain.AssetKind
	KindOther    string
	TestType     domain.TestType
	ScopeText    string
	Position     int
	CreatedAt    string
	UpdatedAt    string
}

// AssetInput is the subset of Asset a caller supplies on create or update. As with EngagementInput,
// UpdateAsset overwrites every field, so an empty TestType is a CHECK violation, not "unchanged".
type AssetInput struct {
	Name      string
	Kind      domain.AssetKind
	KindOther string
	TestType  domain.TestType
	ScopeText string
	Position  int
}

// ErrAssetHasPublishedFindings means DeleteAsset was refused outright because at least one Finding
// referencing the asset has been published (finding.published_revision_id IS NOT NULL) -- the exact
// same test DeleteFinding's own ErrFindingPublished already uses, applied here per finding of the
// asset instead of to one finding directly. Unlike client.id -> engagement.client_id, asset.id ->
// finding.asset_id is declared ON DELETE CASCADE, not RESTRICT, because engagement purge needs the
// cascade to reach findings too; deleting a single asset on its own is the case that must not
// silently take a published finding's own revision history down with it, so this check runs in
// application code instead of relying on the schema to refuse it. There is no confirmation that
// overrides this one, unlike ErrAssetDeleteConfirmationRequired below: a published finding is not
// this asset's alone to discard.
var ErrAssetHasPublishedFindings = errors.New("store: asset has published findings")

// ErrAssetDeleteConfirmationRequired means the asset has at least one Finding, none of them
// published, and DeleteAsset was called with confirmCascade false. Calling it again with
// confirmCascade true deletes the asset and every one of those draft findings together, in the same
// transaction -- the cascade docs/data-model.md section 7 already documents for "Excluir Achado"
// applies transitively once the finding rows themselves go.
var ErrAssetDeleteConfirmationRequired = errors.New("store: asset has findings and requires confirmation to delete")

// CreateAsset inserts a new Asset scoped to engagementID. It returns ErrNotFound if engagementID
// does not name an existing Engagement.
func (s *Store) CreateAsset(ctx context.Context, engagementID string, in AssetInput) (Asset, error) {
	now := time.Now().UTC()
	testType := in.TestType
	if testType == "" {
		testType = domain.TestTypeGrayBox
	}
	a := Asset{
		ID:           s.ids.NewULID(now),
		EngagementID: engagementID,
		Name:         in.Name,
		Kind:         in.Kind,
		KindOther:    in.KindOther,
		TestType:     testType,
		ScopeText:    in.ScopeText,
		Position:     in.Position,
		CreatedAt:    formatTime(now),
		UpdatedAt:    formatTime(now),
	}

	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM engagement WHERE id = ?`, engagementID).Scan(&exists); err != nil {
			return fmt.Errorf("check engagement %s exists: %w", engagementID, err)
		}
		if exists == 0 {
			return ErrNotFound
		}

		_, err := tx.ExecContext(ctx, `
			INSERT INTO asset (id, engagement_id, name, kind, kind_other, test_type, scope_text, position, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.EngagementID, a.Name, string(a.Kind), a.KindOther, string(a.TestType), a.ScopeText, a.Position, a.CreatedAt, a.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert asset: %w", err)
		}
		return nil
	})
	if err != nil {
		return Asset{}, fmt.Errorf("store: create asset in engagement %s: %w", engagementID, err)
	}
	return a, nil
}

// GetAsset returns the Asset identified by assetID, scoped to engagementID. An asset that exists
// but belongs to a different engagement is reported as ErrNotFound, identically to one that does
// not exist at all: the WHERE clause filters on both id and engagement_id together, so a caller
// cannot use a valid assetID to read data outside the engagement scope it claims. See CLAUDE.md's
// invariant that a foreign key guarantees existence, never belonging.
func (s *Store) GetAsset(ctx context.Context, engagementID, assetID string) (Asset, error) {
	a, err := scanAsset(ctx, s.db, engagementID, assetID)
	if err != nil {
		return Asset{}, fmt.Errorf("store: get asset %s in engagement %s: %w", assetID, engagementID, err)
	}
	return a, nil
}

func scanAsset(ctx context.Context, q querier, engagementID, assetID string) (Asset, error) {
	var a Asset
	var kind, testType string
	err := q.QueryRowContext(ctx, `
		SELECT id, engagement_id, name, kind, kind_other, test_type, scope_text, position, created_at, updated_at
		FROM asset WHERE id = ? AND engagement_id = ?`, assetID, engagementID,
	).Scan(&a.ID, &a.EngagementID, &a.Name, &kind, &a.KindOther, &testType, &a.ScopeText, &a.Position, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return Asset{}, wrapNotFound(err)
	}
	a.Kind = domain.AssetKind(kind)
	a.TestType = domain.TestType(testType)
	return a, nil
}

// ListAssets returns every Asset of engagementID, in display order.
func (s *Store) ListAssets(ctx context.Context, engagementID string) (assets []Asset, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, engagement_id, name, kind, kind_other, test_type, scope_text, position, created_at, updated_at
		FROM asset WHERE engagement_id = ? ORDER BY position, id`, engagementID)
	if err != nil {
		return nil, fmt.Errorf("store: list assets of engagement %s: %w", engagementID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var a Asset
		var kind, testType string
		if err := rows.Scan(&a.ID, &a.EngagementID, &a.Name, &kind, &a.KindOther, &testType, &a.ScopeText, &a.Position, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: list assets of engagement %s: %w", engagementID, err)
		}
		a.Kind = domain.AssetKind(kind)
		a.TestType = domain.TestType(testType)
		assets = append(assets, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list assets of engagement %s: %w", engagementID, err)
	}
	return assets, nil
}

// UpdateAsset overwrites the editable fields of the Asset identified by assetID, scoped to
// engagementID with the same belonging check GetAsset applies.
func (s *Store) UpdateAsset(ctx context.Context, engagementID, assetID string, in AssetInput) (Asset, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE asset SET name = ?, kind = ?, kind_other = ?, test_type = ?, scope_text = ?, position = ?, updated_at = ?
		WHERE id = ? AND engagement_id = ?`,
		in.Name, string(in.Kind), in.KindOther, string(in.TestType), in.ScopeText, in.Position,
		formatTime(time.Now().UTC()), assetID, engagementID,
	)
	if err != nil {
		return Asset{}, fmt.Errorf("store: update asset %s in engagement %s: %w", assetID, engagementID, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return Asset{}, fmt.Errorf("store: update asset %s in engagement %s: %w", assetID, engagementID, err)
	}
	return s.GetAsset(ctx, engagementID, assetID)
}

// DeleteAsset removes the Asset identified by assetID, scoped to engagementID, together with any
// Finding referencing it that has never been published -- and everything ON DELETE CASCADE already
// ties to each of those, the same reach DeleteFinding's own doc comment describes (evidence,
// annotations, mappings, retests, the edit lock, coverage rows). Three outcomes, mirroring exactly
// what the caller asked this task to guarantee:
//
//   - No finding references the asset at all: deleted immediately, confirmCascade is ignored.
//   - Every finding referencing it is still a draft (published_revision_id IS NULL): refused with
//     ErrAssetDeleteConfirmationRequired unless confirmCascade is true, in which case the asset and
//     every one of those draft findings are deleted together, in this same transaction.
//   - At least one finding referencing it has been published: refused with
//     ErrAssetHasPublishedFindings, unconditionally -- confirmCascade cannot override this one.
//
// A caller deciding which of the three to show before ever calling this (listing the asset's own
// findings first, e.g. GET /engagements/{id}/findings?asset_id=...) is a UX nicety this function
// does not depend on: the same three outcomes are enforced here regardless, the one place a client
// cannot talk it out of.
//
// Evidence's own encrypted files on disk are not part of the schema cascade -- SQLite has no idea
// evidenceRoot exists -- so this collects every draft finding's evidence storage_path first, deletes
// every row inside the transaction, and only removes each file after the transaction commits, the
// same asymmetry DeleteFinding and DeleteEvidence already accept for the same reason: a file removed
// before a commit that then rolled back would be unrecoverable, while a file removed after a
// successful commit that fails to delete is merely an orphan on disk.
func (s *Store) DeleteAsset(ctx context.Context, engagementID, assetID string, confirmCascade bool, evidenceRoot string) error {
	var files []string
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := scanAsset(ctx, tx, engagementID, assetID); err != nil {
			return err
		}

		rows, err := tx.QueryContext(ctx, `SELECT id, published_revision_id FROM finding WHERE asset_id = ?`, assetID)
		if err != nil {
			return fmt.Errorf("list findings of asset %s: %w", assetID, err)
		}
		var draftFindingIDs []string
		var hasPublished bool
		for rows.Next() {
			var id string
			var publishedRevisionID sql.NullString
			if err := rows.Scan(&id, &publishedRevisionID); err != nil {
				return errors.Join(fmt.Errorf("scan findings of asset %s: %w", assetID, err), rows.Close())
			}
			if publishedRevisionID.Valid {
				hasPublished = true
			} else {
				draftFindingIDs = append(draftFindingIDs, id)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("list findings of asset %s: %w", assetID, err)
		}

		if hasPublished {
			return ErrAssetHasPublishedFindings
		}
		if len(draftFindingIDs) > 0 && !confirmCascade {
			return ErrAssetDeleteConfirmationRequired
		}

		for _, findingID := range draftFindingIDs {
			evRows, err := tx.QueryContext(ctx, `SELECT storage_path FROM evidence WHERE finding_id = ?`, findingID)
			if err != nil {
				return fmt.Errorf("list evidence of finding %s: %w", findingID, err)
			}
			for evRows.Next() {
				var path string
				if err := evRows.Scan(&path); err != nil {
					return errors.Join(fmt.Errorf("scan evidence of finding %s: %w", findingID, err), evRows.Close())
				}
				files = append(files, path)
			}
			if err := errors.Join(evRows.Err(), evRows.Close()); err != nil {
				return fmt.Errorf("list evidence of finding %s: %w", findingID, err)
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM asset WHERE id = ?`, assetID); err != nil {
			return fmt.Errorf("delete asset: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: delete asset %s in engagement %s: %w", assetID, engagementID, err)
	}

	for _, path := range files {
		if rmErr := os.Remove(evidenceFilePath(evidenceRoot, path)); rmErr != nil && !os.IsNotExist(rmErr) {
			return fmt.Errorf("store: delete asset %s in engagement %s: remove evidence file: %w", assetID, engagementID, rmErr)
		}
	}
	return nil
}
