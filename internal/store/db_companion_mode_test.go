// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWALCompanionsTakeTheirModeFromTheDatabase measures where peart.db-wal and peart.db-shm get
// their permissions from, because the handbook tells the operator what to do about them and that
// instruction is only right if the answer is "from the database file".
//
// Two samples with different database modes, not one: with a single sample, a companion born of the
// process umask and a companion inheriting from the database are indistinguishable whenever the two
// happen to agree. 0600 and 0660 differ in the group bits, which is exactly the half the portal
// depends on, so a companion that follows one but not the other is caught.
//
// The database is opened, written to and closed cleanly first. SQLite deletes the companions when
// the last connection closes cleanly, so this is what makes the second open create them fresh,
// after the chmod, rather than leaving the test reading files born before it.
//
// This asserts the behaviour of modernc.org/sqlite, not of our code, and it will therefore fail if
// a driver upgrade changes it. That is the feature, not the defect: the paragraph in
// installation/configuration.md rests on this behaviour, and a driver that stopped doing it would
// make that paragraph wrong with nothing else to notice. Do not relax this on the first red of a
// dependency bump -- read what changed and fix the handbook with it.
func TestWALCompanionsTakeTheirModeFromTheDatabase(t *testing.T) {
	tests := []struct {
		name   string
		dbMode os.FileMode
	}{
		{name: "owner only", dbMode: 0o600},
		{name: "group readable and writable", dbMode: 0o660},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "peart.db")

			db, err := Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if _, err := db.Exec(`CREATE TABLE companion_probe (id INTEGER PRIMARY KEY)`); err != nil {
				t.Fatalf("create table: %v", err)
			}
			closeT(t, db)

			for _, suffix := range []string{"-wal", "-shm"} {
				if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
					t.Fatalf("%s still exists after a clean close (err=%v), so the second open would "+
						"not create it and this sample would measure a file born before the chmod",
						filepath.Base(path+suffix), err)
				}
			}

			if err := os.Chmod(path, tt.dbMode); err != nil {
				t.Fatalf("chmod the database to %04o: %v", tt.dbMode, err)
			}

			db, err = Open(path)
			if err != nil {
				t.Fatalf("reopen: %v", err)
			}
			t.Cleanup(func() { closeT(t, db) })
			if _, err := db.Exec(`INSERT INTO companion_probe DEFAULT VALUES`); err != nil {
				t.Fatalf("write to create the companions: %v", err)
			}

			for _, suffix := range []string{"", "-wal", "-shm"} {
				info, err := os.Stat(path + suffix)
				if err != nil {
					t.Fatalf("stat %s: %v", filepath.Base(path+suffix), err)
				}
				got := info.Mode().Perm()
				t.Logf("%s mode %04o", filepath.Base(path+suffix), got)
				if got != tt.dbMode {
					t.Errorf("%s mode = %04o, want %04o, the mode of the database file it belongs to",
						filepath.Base(path+suffix), got, tt.dbMode)
				}
			}
		})
	}
}
