package timetrack

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"testing"

	"megaapp-back/internal/httpx/legacy"
	"megaapp-back/internal/platform/idempotency"
	"megaapp-back/internal/platform/sqlite"

	_ "modernc.org/sqlite"
)

// testCatalog is a small catalog: Game with ATS, Media with a background Youtube and a
// non-background Reddit, plus an archived variant of Game.
type testCatalog struct {
	gameID, mediaID                            int64
	atsID, archivedGameID, youtubeID, redditID int64
}

func seedTestCatalog(t *testing.T, service *Service, userID int64) testCatalog {
	t.Helper()
	var c testCatalog
	c.gameID = createTestActivity(t, service, userID, "Game")
	c.mediaID = createTestActivity(t, service, userID, "Media")
	c.atsID = createTestVariant(t, service, userID, VariantInput{ActivityID: c.gameID, Name: "ATS"})
	c.archivedGameID = createTestVariant(t, service, userID, VariantInput{ActivityID: c.gameID, Name: "Old game", IsArchived: true})
	c.youtubeID = createTestVariant(t, service, userID, VariantInput{ActivityID: c.mediaID, Name: "Youtube", IsBackground: true})
	c.redditID = createTestVariant(t, service, userID, VariantInput{ActivityID: c.mediaID, Name: "Reddit"})
	return c
}

func entryAt(variantID int64, startAt string, endAt string) EntryInput {
	return EntryInput{
		VariantID: variantID,
		StartAt:   startAt, EndAt: endAt,
	}
}

func TestServiceEntryOverlap(t *testing.T) {
	tests := []struct {
		name         string
		startAt      string
		endAt        string
		wantConflict bool
	}{
		{"intersecting", "2026-07-06T11:00:00", "2026-07-06T13:00:00", true},
		{"inside", "2026-07-06T10:00:00", "2026-07-06T11:00:00", true},
		{"touching end", "2026-07-06T12:00:00", "2026-07-06T13:00:00", false},
		{"touching start", "2026-07-06T08:00:00", "2026-07-06T09:00:00", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTimetrackTestDB(t)
			insertTimetrackTestUser(t, db, 1, "alice")
			service := newTestService(db)
			catalog := seedTestCatalog(t, service, 1)

			if _, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(catalog.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00")); err != nil {
				t.Fatalf("CreateEntry() first error = %v", err)
			}
			_, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(catalog.redditID, tt.startAt, tt.endAt))
			if gotConflict := legacy.ErrorKindOf(err) == legacy.ErrorKindConflict; gotConflict != tt.wantConflict {
				t.Fatalf("CreateEntry() error = %v, want conflict = %v", err, tt.wantConflict)
			}
		})
	}
}

func TestServiceEntryOverlapIgnoresOtherUsers(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	insertTimetrackTestUser(t, db, 2, "bob")
	service := newTestService(db)
	alice := seedTestCatalog(t, service, 1)
	bob := seedTestCatalog(t, service, 2)

	if _, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(alice.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00")); err != nil {
		t.Fatalf("CreateEntry() alice error = %v", err)
	}
	if _, err := service.CreateEntry(context.Background(), 2, rand.Text(), entryAt(bob.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00")); err != nil {
		t.Fatalf("CreateEntry() bob error = %v, want success", err)
	}
}

func TestServiceEntryEndAtMustBeAfterStartAt(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	catalog := seedTestCatalog(t, service, 1)

	_, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(catalog.atsID, "2026-07-06T12:00:00", "2026-07-06T09:00:00"))
	if legacy.ErrorKindOf(err) != legacy.ErrorKindValidation {
		t.Fatalf("CreateEntry() error kind = %v, want validation", legacy.ErrorKindOf(err))
	}
}

func TestServiceCreateEntrySelectionValidation(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	insertTimetrackTestUser(t, db, 2, "bob")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)
	bob := seedTestCatalog(t, service, 2)
	archivedActivityID := createTestActivity(t, service, 1, "Old")
	oldActivityVariantID := createTestVariant(t, service, 1, VariantInput{ActivityID: archivedActivityID, Name: "Old thing"})
	if err := service.UpdateActivity(context.Background(), 1, archivedActivityID, ActivityInput{Name: "Old", Color: "#123456", IsArchived: true}); err != nil {
		t.Fatalf("UpdateActivity() error = %v", err)
	}

	tests := []struct {
		name      string
		selection EntrySelection
		wantValid bool
	}{
		{"variant", EntrySelection{VariantID: c.atsID}, true},
		{"variant and background", EntrySelection{VariantID: c.atsID, BackgroundVariantID: &c.youtubeID}, true},
		{"no variant", EntrySelection{}, false},
		{"unknown variant", EntrySelection{VariantID: 999}, false},
		{"variant of an archived activity", EntrySelection{VariantID: oldActivityVariantID}, false},
		{"archived variant", EntrySelection{VariantID: c.archivedGameID}, false},
		{"background not marked as background", EntrySelection{VariantID: c.atsID, BackgroundVariantID: &c.redditID}, false},
		{"background of the same activity", EntrySelection{VariantID: c.redditID, BackgroundVariantID: &c.youtubeID}, true},
		{"variant as its own background", EntrySelection{VariantID: c.youtubeID, BackgroundVariantID: &c.youtubeID}, false},
		{"another user's variant", EntrySelection{VariantID: bob.atsID}, false},
		{"another user's background", EntrySelection{VariantID: c.atsID, BackgroundVariantID: &bob.youtubeID}, false},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Each case gets its own hour so valid ones never collide as overlaps.
			startAt := fmt.Sprintf("2026-07-06T%02d:00:00", 10+i)
			endAt := fmt.Sprintf("2026-07-06T%02d:30:00", 10+i)
			_, err := service.CreateEntry(context.Background(), 1, rand.Text(), EntryInput{
				EntrySelection: tt.selection,
				StartAt:        startAt, EndAt: endAt,
			})
			if tt.wantValid && err != nil {
				t.Fatalf("CreateEntry() error = %v, want success", err)
			}
			if !tt.wantValid && legacy.ErrorKindOf(err) != legacy.ErrorKindValidation {
				t.Fatalf("CreateEntry() error = %v, want validation", err)
			}
		})
	}
}

func TestServiceUpdateEntryTimeKeepsSelectionAndExcludesItself(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)

	entryID, err := service.CreateEntry(context.Background(), 1, rand.Text(), EntryInput{
		VariantID: c.atsID, BackgroundVariantID: &c.youtubeID,
		StartAt: "2026-07-06T09:00:00", EndAt: "2026-07-06T12:00:00",
	})
	if err != nil {
		t.Fatalf("CreateEntry() error = %v", err)
	}

	if err := service.UpdateEntryTime(context.Background(), 1, rand.Text(), entryID, EntryTime{StartAt: "2026-07-06T09:30:00", EndAt: "2026-07-06T12:30:00"}); err != nil {
		t.Fatalf("UpdateEntryTime() error = %v, want success (moving itself)", err)
	}

	entry := getTestEntry(t, service, entryID)
	if entry.StartAt != "2026-07-06T09:30:00" || entry.EndAt != "2026-07-06T12:30:00" {
		t.Fatalf("entry time = %s–%s, want 09:30–12:30", entry.StartAt, entry.EndAt)
	}
	if entry.VariantID != c.atsID || entry.BackgroundVariantID == nil || *entry.BackgroundVariantID != c.youtubeID {
		t.Fatalf("entry selection changed: %+v", entry)
	}
}

func TestServiceUpdateEntrySelectionKeepsTime(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)

	entryID, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(c.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00"))
	if err != nil {
		t.Fatalf("CreateEntry() error = %v", err)
	}

	if err := service.UpdateEntrySelection(context.Background(), 1, rand.Text(), entryID, EntrySelection{VariantID: c.redditID, BackgroundVariantID: &c.youtubeID}); err != nil {
		t.Fatalf("UpdateEntrySelection() error = %v", err)
	}

	entry := getTestEntry(t, service, entryID)
	if entry.VariantID != c.redditID || entry.BackgroundVariantID == nil {
		t.Fatalf("entry selection = %+v, want Reddit with background", entry)
	}
	if entry.StartAt != "2026-07-06T09:00:00" || entry.EndAt != "2026-07-06T12:00:00" {
		t.Fatalf("entry time changed: %s–%s", entry.StartAt, entry.EndAt)
	}
}

func TestServiceCreateActivityAddsItsFirstVariant(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)

	created, err := service.CreateActivity(context.Background(), 1, ActivityInput{Name: "Meal", Color: "#336699"})
	if err != nil {
		t.Fatalf("CreateActivity() error = %v", err)
	}

	catalog, err := service.GetCatalog(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetCatalog() error = %v", err)
	}
	if len(catalog.Variants) != 1 {
		t.Fatalf("variants = %+v, want one variant of the new activity", catalog.Variants)
	}
	variant := catalog.Variants[0]
	if variant.ID != created.VariantID || variant.ActivityID != created.ID || variant.Name != "Meal" {
		t.Fatalf("variant = %+v, want \"Meal\" #%d of activity #%d", variant, created.VariantID, created.ID)
	}
}

func TestServiceDeleteVariantKeepsTheLastOne(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)

	created, err := service.CreateActivity(context.Background(), 1, ActivityInput{Name: "Sport", Color: "#336699"})
	if err != nil {
		t.Fatalf("CreateActivity() error = %v", err)
	}
	if err := service.DeleteVariant(context.Background(), 1, created.VariantID); legacy.ErrorCodeOf(err) != ErrorCodeVariantLastOfActivity {
		t.Fatalf("DeleteVariant(last) error = %v, want %s", err, ErrorCodeVariantLastOfActivity)
	}

	extraID := createTestVariant(t, service, 1, VariantInput{ActivityID: created.ID, Name: "Run"})
	if err := service.DeleteVariant(context.Background(), 1, extraID); err != nil {
		t.Fatalf("DeleteVariant(extra) error = %v", err)
	}
}

func TestServiceActivityColorValidation(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)

	for _, color := range []string{"", "red", "#12345", "#1234567", "123456"} {
		_, err := service.CreateActivity(context.Background(), 1, ActivityInput{Name: "Game", Color: color})
		if legacy.ErrorKindOf(err) != legacy.ErrorKindValidation {
			t.Fatalf("CreateActivity(color %q) error = %v, want validation", color, err)
		}
	}
}

func TestServiceVariantCannotMoveToAnotherActivity(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)

	err := service.UpdateVariant(context.Background(), 1, c.atsID, VariantInput{ActivityID: c.mediaID, Name: "ATS"})
	if legacy.ErrorKindOf(err) != legacy.ErrorKindValidation {
		t.Fatalf("UpdateVariant() error = %v, want validation", err)
	}
}

func TestServiceVariantDeleteBlockedWhileUsed(t *testing.T) {
	tests := []struct {
		name      string
		selection func(c testCatalog) EntrySelection
		variantID func(c testCatalog) int64
	}{
		{
			name:      "as variant",
			selection: func(c testCatalog) EntrySelection { return EntrySelection{VariantID: c.atsID} },
			variantID: func(c testCatalog) int64 { return c.atsID },
		},
		{
			name: "as background",
			selection: func(c testCatalog) EntrySelection {
				return EntrySelection{VariantID: c.atsID, BackgroundVariantID: &c.youtubeID}
			},
			variantID: func(c testCatalog) int64 { return c.youtubeID },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openTimetrackTestDB(t)
			insertTimetrackTestUser(t, db, 1, "alice")
			service := newTestService(db)
			c := seedTestCatalog(t, service, 1)

			entryID, err := service.CreateEntry(context.Background(), 1, rand.Text(), EntryInput{
				EntrySelection: tt.selection(c),
				StartAt:        "2026-07-06T09:00:00", EndAt: "2026-07-06T10:00:00",
			})
			if err != nil {
				t.Fatalf("CreateEntry() error = %v", err)
			}
			if err := service.DeleteVariant(context.Background(), 1, tt.variantID(c)); legacy.ErrorCodeOf(err) != ErrorCodeVariantInUse {
				t.Fatalf("DeleteVariant() error = %v, want %s", err, ErrorCodeVariantInUse)
			}

			if err := service.DeleteEntry(context.Background(), 1, rand.Text(), entryID); err != nil {
				t.Fatalf("DeleteEntry() error = %v", err)
			}
			if err := service.DeleteVariant(context.Background(), 1, tt.variantID(c)); err != nil {
				t.Fatalf("DeleteVariant() after entry delete error = %v", err)
			}
		})
	}
}

func TestServiceActivityDeleteRestrictedByForeignKey(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)

	if _, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(c.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00")); err != nil {
		t.Fatalf("CreateEntry() error = %v", err)
	}
	if _, err := db.Exec(`DELETE FROM timeVariant WHERE id = ?`, c.atsID); err == nil {
		t.Fatal("DELETE used timeVariant error = nil, want FK restrict violation")
	}
	if _, err := db.Exec(`DELETE FROM timeActivity WHERE id = ?`, c.gameID); err == nil {
		t.Fatal("DELETE timeActivity error = nil, want FK restrict violation")
	}
}

func TestServiceConcurrentOverlappingCreatesExactlyOneSucceeds(t *testing.T) {
	db := openTimetrackTestDB(t)
	insertTimetrackTestUser(t, db, 1, "alice")
	service := newTestService(db)
	c := seedTestCatalog(t, service, 1)

	const attempts = 10
	var wg sync.WaitGroup
	var successCount, conflictCount int64
	var mu sync.Mutex

	for range attempts {
		wg.Go(func() {
			_, err := service.CreateEntry(context.Background(), 1, rand.Text(), entryAt(c.atsID, "2026-07-06T09:00:00", "2026-07-06T12:00:00"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successCount++
			case legacy.ErrorKindOf(err) == legacy.ErrorKindConflict:
				conflictCount++
			default:
				t.Errorf("CreateEntry() unexpected error = %v", err)
			}
		})
	}
	wg.Wait()

	if successCount != 1 {
		t.Fatalf("successCount = %d, want 1", successCount)
	}
	if conflictCount != attempts-1 {
		t.Fatalf("conflictCount = %d, want %d", conflictCount, attempts-1)
	}
}

func createTestActivity(t *testing.T, service *Service, userID int64, name string) int64 {
	t.Helper()
	created, err := service.CreateActivity(context.Background(), userID, ActivityInput{Name: name, Color: "#336699"})
	if err != nil {
		t.Fatalf("CreateActivity() error = %v", err)
	}
	return created.ID
}

func createTestVariant(t *testing.T, service *Service, userID int64, input VariantInput) int64 {
	t.Helper()
	id, err := service.CreateVariant(context.Background(), userID, input)
	if err != nil {
		t.Fatalf("CreateVariant() error = %v", err)
	}
	return id
}

func getTestEntry(t *testing.T, service *Service, entryID int64) Entry {
	t.Helper()
	entry, err := service.repo.GetEntryByID(context.Background(), 1, entryID)
	if err != nil || entry == nil {
		t.Fatalf("GetEntryByID() = %v, %v", entry, err)
	}
	return *entry
}

func newTestService(db *sql.DB) *Service {
	write := sqlite.WriteDB{DB: db}
	return NewService(NewRepository(db, write), idempotency.NewStore(write))
}

func openTimetrackTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}

	schema := `
		PRAGMA foreign_keys = ON;

		CREATE TABLE users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT,
			hashedPassword TEXT,
			isAdmin BOOLEAN
		);

		CREATE TABLE syncOperations (
			id TEXT PRIMARY KEY,
			userId INTEGER NOT NULL,
			createdAt TEXT NOT NULL,
			resultJSON TEXT NOT NULL
		);

		CREATE TABLE auth_sessions (
			id TEXT PRIMARY KEY,
			secretHash BLOB NOT NULL,
			userId INTEGER NOT NULL,
			createdAt TEXT NOT NULL,
			expiresAt TEXT NOT NULL,
			renewedAt TEXT NOT NULL,
			revokedAt TEXT
		);

	`

	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		t.Fatalf("Exec() error = %v", err)
	}
	// The real migration, so the tests never drift from the shipped schema.
	timeSchema, err := os.ReadFile("../../migrations/000016_2026-11-11_time_schema.sql")
	if err != nil {
		_ = db.Close()
		t.Fatalf("ReadFile() error = %v", err)
	}
	if _, err := db.Exec(string(timeSchema)); err != nil {
		_ = db.Close()
		t.Fatalf("Exec() time schema error = %v", err)
	}

	// :memory: without shared cache gives each new pool connection its own
	// blank database — pin the pool to one connection so concurrent tests
	// (see TestServiceConcurrentOverlappingCreatesExactlyOneSucceeds) all
	// see the same data, same as the single-connection setup in production.
	db.SetMaxOpenConns(1)

	t.Cleanup(func() {
		_ = db.Close()
	})

	return db
}

func insertTimetrackTestUser(t *testing.T, db *sql.DB, userID int64, username string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO users (id, username, hashedPassword, isAdmin) VALUES (?, ?, 'hash', 0)`, userID, username); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
}
