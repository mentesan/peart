package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/mentesan/peart/internal/domain"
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
	CreatedAt   string
	UpdatedAt   string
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
// references the client. engagement.client_id is declared ON DELETE RESTRICT, so SQLite itself
// refuses the delete; this translates that refusal into a sentinel instead of letting a raw
// "FOREIGN KEY constraint failed" reach a caller, per CLAUDE.md's rule that an error returned to a
// user never reveals internal detail.
var ErrClientHasEngagements = errors.New("store: client has engagements")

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
		SELECT id, legal_name, display_name, notes, is_active, created_at, updated_at
		FROM client WHERE id = ?`, id,
	).Scan(&c.ID, &c.LegalName, &c.DisplayName, &c.Notes, &c.IsActive, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return Client{}, fmt.Errorf("store: get client %s: %w", id, wrapNotFound(err))
	}
	return c, nil
}

// ListClients returns clients whose legal or display name contains query (case sensitive; SQLite's
// default LIKE collation for ASCII, which is what every other text search in this codebase already
// relies on), ordered by id -- a ULID, so this is also creation order -- starting strictly after
// the id named by after, up to limit rows. query and after empty mean "no filter" and "from the
// start" respectively; this is the keyset shape internal/httpapi/page.go's Paginate expects,
// including that a caller wanting page detection passes limit one larger than the page size it
// actually wants to show.
func (s *Store) ListClients(ctx context.Context, query, after string, limit int) (clients []Client, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, legal_name, display_name, notes, is_active, created_at, updated_at
		FROM client
		WHERE (? = '' OR legal_name LIKE '%' || ? || '%' OR display_name LIKE '%' || ? || '%')
		  AND (? = '' OR id > ?)
		ORDER BY id
		LIMIT ?`,
		query, query, query, after, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list clients: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.ID, &c.LegalName, &c.DisplayName, &c.Notes, &c.IsActive, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: list clients: %w", err)
		}
		clients = append(clients, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list clients: %w", err)
	}
	return clients, nil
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

// DeleteClient removes the Client identified by id. It is refused with ErrClientHasEngagements
// while any Engagement still references the client: engagement.client_id is ON DELETE RESTRICT
// precisely so that deleting a client can never silently orphan or destroy engagement history.
func (s *Store) DeleteClient(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM client WHERE id = ?`, id)
	if err != nil {
		if isConstraintViolation(err) {
			return ErrClientHasEngagements
		}
		return fmt.Errorf("store: delete client %s: %w", id, err)
	}
	if err := requireRowsAffected(result); err != nil {
		return fmt.Errorf("store: delete client %s: %w", id, err)
	}
	return nil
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
	ID              string
	ClientID        string
	Code            string
	Title           string
	Status          domain.EngagementStatus
	LeadUserID      *string
	StartsOn        *string
	EndsOn          *string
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
	CreatedAt       string
	UpdatedAt       string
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
	ClientID        string
	Title           string
	Status          domain.EngagementStatus
	LeadUserID      *string
	StartsOn        *string
	EndsOn          *string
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
			CreatedAt:       formatTime(now),
			UpdatedAt:       formatTime(now),
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO engagement (
				id, client_id, code, title, status, lead_user_id, starts_on, ends_on,
				test_window_start, test_window_end, timezone, report_locale, portal_profile_id,
				scope_text, methodology_text, retention_until, retention_owner, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.ID, e.ClientID, e.Code, e.Title, string(e.Status), e.LeadUserID, e.StartsOn, e.EndsOn,
			e.TestWindowStart, e.TestWindowEnd, e.Timezone, e.ReportLocale, e.PortalProfileID,
			e.ScopeText, e.MethodologyText, e.RetentionUntil, e.RetentionOwner, e.CreatedAt, e.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert engagement: %w", err)
		}

		return replaceEngagementSourceIPs(ctx, tx, s, e.ID, e.SourceIPs)
	})
	if err != nil {
		return Engagement{}, fmt.Errorf("store: create engagement: %w", err)
	}
	return e, nil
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

func scanEngagement(ctx context.Context, q querier, id string) (Engagement, error) {
	var e Engagement
	var status string
	err := q.QueryRowContext(ctx, `
		SELECT id, client_id, code, title, status, lead_user_id, starts_on, ends_on,
		       test_window_start, test_window_end, timezone, report_locale, portal_profile_id,
		       scope_text, methodology_text, retention_until, retention_owner, created_at, updated_at
		FROM engagement WHERE id = ?`, id,
	).Scan(
		&e.ID, &e.ClientID, &e.Code, &e.Title, &status, &e.LeadUserID, &e.StartsOn, &e.EndsOn,
		&e.TestWindowStart, &e.TestWindowEnd, &e.Timezone, &e.ReportLocale, &e.PortalProfileID,
		&e.ScopeText, &e.MethodologyText, &e.RetentionUntil, &e.RetentionOwner, &e.CreatedAt, &e.UpdatedAt,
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

// ListEngagements returns Engagements matching filter, ordered by id -- a ULID, so this is also
// creation order -- starting strictly after the id named by after, up to limit rows. after empty
// means "from the start"; this is the keyset shape internal/httpapi/page.go's Paginate expects,
// including that a caller wanting page detection passes limit one larger than the page size it
// actually wants to show.
func (s *Store) ListEngagements(ctx context.Context, filter EngagementFilter, after string, limit int) ([]Engagement, error) {
	ids, err := listEngagementIDs(ctx, s.db, filter, after, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list engagements: %w", err)
	}

	engagements := make([]Engagement, 0, len(ids))
	for _, id := range ids {
		e, err := scanEngagement(ctx, s.db, id)
		if err != nil {
			return nil, fmt.Errorf("store: list engagements: %w", err)
		}
		engagements = append(engagements, e)
	}
	return engagements, nil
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
func (s *Store) UpdateEngagement(ctx context.Context, id string, in EngagementInput) (Engagement, error) {
	var e Engagement
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			UPDATE engagement SET
				client_id = ?, title = ?, status = ?, lead_user_id = ?, starts_on = ?, ends_on = ?,
				test_window_start = ?, test_window_end = ?, timezone = ?, report_locale = ?,
				portal_profile_id = ?, scope_text = ?, methodology_text = ?, retention_until = ?,
				retention_owner = ?, updated_at = ?
			WHERE id = ?`,
			in.ClientID, in.Title, string(in.Status), in.LeadUserID, in.StartsOn, in.EndsOn,
			in.TestWindowStart, in.TestWindowEnd, in.Timezone, in.ReportLocale, in.PortalProfileID,
			in.ScopeText, in.MethodologyText, in.RetentionUntil, in.RetentionOwner,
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

// ErrAssetHasFindings means DeleteAsset was refused because at least one Finding still references
// the asset. Unlike client.id -> engagement.client_id, asset.id -> finding.asset_id is declared ON
// DELETE CASCADE, not RESTRICT, because engagement purge needs the cascade to reach findings too;
// deleting a single asset on its own is the case that must not silently take its findings with it,
// so this check runs in application code instead of relying on the schema to refuse it.
var ErrAssetHasFindings = errors.New("store: asset has findings")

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

// DeleteAsset removes the Asset identified by assetID, scoped to engagementID. It is refused with
// ErrAssetHasFindings while any Finding still references the asset, checked and enforced here
// because, unlike client -> engagement, the schema's own foreign key (ON DELETE CASCADE) would
// otherwise let the delete silently take every one of the asset's findings down with it.
func (s *Store) DeleteAsset(ctx context.Context, engagementID, assetID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := scanAsset(ctx, tx, engagementID, assetID); err != nil {
			return err
		}

		var findingCount int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM finding WHERE asset_id = ?`, assetID).Scan(&findingCount); err != nil {
			return fmt.Errorf("count findings of asset %s: %w", assetID, err)
		}
		if findingCount > 0 {
			return ErrAssetHasFindings
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM asset WHERE id = ?`, assetID); err != nil {
			return fmt.Errorf("delete asset: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: delete asset %s in engagement %s: %w", assetID, engagementID, err)
	}
	return nil
}
