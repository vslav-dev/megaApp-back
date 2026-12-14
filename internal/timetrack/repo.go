package timetrack

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"megaapp-back/internal/platform/sqlite"
)

var ErrOverlap = errors.New("time entry overlaps an existing entry")

type Repository struct {
	db    *sql.DB
	write sqlite.WriteDB
}

func NewRepository(read *sql.DB, write sqlite.WriteDB) *Repository {
	return &Repository{db: read, write: write}
}

type rowScanner interface {
	Scan(dest ...any) error
}

// ---------- Activity ----------

const activityColumns = `id, name, color, isArchived, createdAt, updatedAt`

func (r *Repository) ListActivities(ctx context.Context, userID int64) ([]Activity, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+activityColumns+`
		FROM timeActivity
		WHERE userId = ?
		ORDER BY name ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list activities: %w", err)
	}
	return collectRows(rows, scanActivity, "activities")
}

func (r *Repository) GetActivityByID(ctx context.Context, userID int64, id int64) (*Activity, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT `+activityColumns+`
		FROM timeActivity
		WHERE id = ? AND userId = ?
	`, id, userID)
	return scanOne(row, scanActivity, "activity")
}

// CreateActivity also creates its first variant, named like the activity: every activity has at
// least one variant, since an entry is always a variant.
// BeginTx opens a transaction on the single write connection, for a write made of several inserts.
func (r *Repository) BeginTx(ctx context.Context) (*sql.Tx, error) {
	tx, err := r.write.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin time write: %w", err)
	}
	return tx, nil
}

func (r *Repository) CreateActivity(ctx context.Context, tx *sql.Tx, userID int64, input ActivityInput, now string) (int64, error) {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO timeActivity (userId, name, color, isArchived, createdAt, updatedAt)
		VALUES (?, ?, ?, ?, ?, ?)
	`, userID, input.Name, input.Color, boolToInt64(input.IsArchived), now, now)
	if err != nil {
		return 0, fmt.Errorf("create activity: %w", err)
	}
	return lastInsertID(result, "activity")
}

func (r *Repository) UpdateActivity(ctx context.Context, userID int64, id int64, input ActivityInput, now string) error {
	result, err := r.write.ExecContext(ctx, `
		UPDATE timeActivity
		SET name = ?, color = ?, isArchived = ?, updatedAt = ?
		WHERE id = ? AND userId = ?
	`, input.Name, input.Color, boolToInt64(input.IsArchived), now, id, userID)
	if err != nil {
		return fmt.Errorf("update activity: %w", err)
	}
	return requireChangedRow(result, "update activity")
}

// ---------- Variant ----------

const variantColumns = `id, activityId, name, isBackground, isArchived, createdAt, updatedAt`

func (r *Repository) ListVariants(ctx context.Context, userID int64) ([]Variant, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+variantColumns+`
		FROM timeVariant
		WHERE userId = ?
		ORDER BY name ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list variants: %w", err)
	}
	return collectRows(rows, scanVariant, "variants")
}

func (r *Repository) GetVariantByID(ctx context.Context, userID int64, id int64) (*Variant, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT `+variantColumns+`
		FROM timeVariant
		WHERE id = ? AND userId = ?
	`, id, userID)
	return scanOne(row, scanVariant, "variant")
}

func (r *Repository) CreateVariant(ctx context.Context, tx *sql.Tx, userID int64, input VariantInput, now string) (int64, error) {
	result, err := tx.ExecContext(ctx, `
		INSERT INTO timeVariant (userId, activityId, name, isBackground, isArchived, createdAt, updatedAt)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, userID, input.ActivityID, input.Name, boolToInt64(input.IsBackground), boolToInt64(input.IsArchived), now, now)
	if err != nil {
		return 0, fmt.Errorf("create variant: %w", err)
	}
	return lastInsertID(result, "variant")
}

// UpdateVariant never moves a variant to another activity: every entry of that variant would
// silently change its activity with it.
func (r *Repository) UpdateVariant(ctx context.Context, userID int64, id int64, input VariantInput, now string) error {
	result, err := r.write.ExecContext(ctx, `
		UPDATE timeVariant
		SET name = ?, isBackground = ?, isArchived = ?, updatedAt = ?
		WHERE id = ? AND userId = ?
	`, input.Name, boolToInt64(input.IsBackground), boolToInt64(input.IsArchived), now, id, userID)
	if err != nil {
		return fmt.Errorf("update variant: %w", err)
	}
	return requireChangedRow(result, "update variant")
}

func (r *Repository) DeleteVariant(ctx context.Context, userID int64, id int64) error {
	result, err := r.write.ExecContext(ctx, `
		DELETE FROM timeVariant
		WHERE id = ? AND userId = ?
	`, id, userID)
	if err != nil {
		return fmt.Errorf("delete variant: %w", err)
	}
	return requireChangedRow(result, "delete variant")
}

func (r *Repository) CountVariantsOfActivity(ctx context.Context, userID int64, activityID int64) (int64, error) {
	var count int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM timeVariant WHERE activityId = ? AND userId = ?
	`, activityID, userID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count variants of activity: %w", err)
	}
	return count, nil
}

// CountEntriesUsingVariant blocks deleting a variant that entries still reference, as their
// variant or as their background.
func (r *Repository) CountEntriesUsingVariant(ctx context.Context, variantID int64) (int64, error) {
	var count int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM timeEntry WHERE variantId = ? OR backgroundVariantId = ?
	`, variantID, variantID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count entries using variant: %w", err)
	}
	return count, nil
}

// ---------- Catalog ----------

func (r *Repository) GetCatalog(ctx context.Context, userID int64) (Catalog, error) {
	activities, err := r.ListActivities(ctx, userID)
	if err != nil {
		return Catalog{}, err
	}
	variants, err := r.ListVariants(ctx, userID)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Activities: activities, Variants: variants}, nil
}

// ---------- Entry ----------

const entryColumns = `id, variantId, backgroundVariantId, startAt, endAt, createdAt, updatedAt`

func (r *Repository) ListEntries(ctx context.Context, userID int64, start *string) ([]Entry, error) {
	var rows *sql.Rows
	var err error
	if start == nil {
		rows, err = r.db.QueryContext(ctx, `
			SELECT `+entryColumns+`
			FROM timeEntry
			WHERE userId = ?
			ORDER BY startAt ASC
		`, userID)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT `+entryColumns+`
			FROM timeEntry
			WHERE userId = ? AND startAt >= ?
			ORDER BY startAt ASC
		`, userID, *start)
	}
	if err != nil {
		return nil, fmt.Errorf("list entries: %w", err)
	}
	return collectRows(rows, scanEntry, "entries")
}

func (r *Repository) GetEntryByID(ctx context.Context, userID int64, entryID int64) (*Entry, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT `+entryColumns+`
		FROM timeEntry
		WHERE id = ? AND userId = ?
	`, entryID, userID)
	return scanOne(row, scanEntry, "entry")
}

// CreateEntry checks for an overlap and inserts inside the caller's write transaction: the single
// write connection serializes it against every other write, so the check and the insert can't
// interleave with a concurrent request.
func (r *Repository) CreateEntry(ctx context.Context, tx *sql.Tx, userID int64, input EntryInput, now string) (int64, error) {
	if err := ensureNoOverlap(ctx, tx, userID, input.EntryTime, nil); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO timeEntry (userId, variantId, backgroundVariantId, startAt, endAt, createdAt, updatedAt)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, userID, input.VariantID, input.BackgroundVariantID, input.StartAt, input.EndAt, now, now)
	if err != nil {
		return 0, fmt.Errorf("create entry: %w", err)
	}
	return lastInsertID(result, "entry")
}

// UpdateEntryTime writes only the interval; the selection is left untouched.
func (r *Repository) UpdateEntryTime(ctx context.Context, tx *sql.Tx, userID int64, entryID int64, input EntryTime, now string) error {
	if err := ensureNoOverlap(ctx, tx, userID, input, &entryID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE timeEntry
		SET startAt = ?, endAt = ?, updatedAt = ?
		WHERE id = ? AND userId = ?
	`, input.StartAt, input.EndAt, now, entryID, userID)
	if err != nil {
		return fmt.Errorf("update entry time: %w", err)
	}
	return requireChangedRow(result, "update entry time")
}

// UpdateEntrySelection writes only the selection; the interval is left untouched.
func (r *Repository) UpdateEntrySelection(ctx context.Context, tx *sql.Tx, userID int64, entryID int64, input EntrySelection, now string) error {
	result, err := tx.ExecContext(ctx, `
		UPDATE timeEntry
		SET variantId = ?, backgroundVariantId = ?, updatedAt = ?
		WHERE id = ? AND userId = ?
	`, input.VariantID, input.BackgroundVariantID, now, entryID, userID)
	if err != nil {
		return fmt.Errorf("update entry selection: %w", err)
	}
	return requireChangedRow(result, "update entry selection")
}

func (r *Repository) DeleteEntry(ctx context.Context, tx *sql.Tx, userID int64, entryID int64) error {
	result, err := tx.ExecContext(ctx, `
		DELETE FROM timeEntry
		WHERE id = ? AND userId = ?
	`, entryID, userID)
	if err != nil {
		return fmt.Errorf("delete entry: %w", err)
	}
	return requireChangedRow(result, "delete entry")
}

// ensureNoOverlap fails with ErrOverlap when another entry of the user intersects
// [startAt, endAt) (endAt exclusive). excludeID skips the entry being updated.
func ensureNoOverlap(ctx context.Context, tx *sql.Tx, userID int64, interval EntryTime, excludeID *int64) error {
	var count int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM timeEntry
		WHERE userId = ? AND startAt < ? AND endAt > ? AND (? IS NULL OR id != ?)
	`, userID, interval.EndAt, interval.StartAt, excludeID, excludeID).Scan(&count); err != nil {
		return fmt.Errorf("check entry overlap: %w", err)
	}
	if count > 0 {
		return ErrOverlap
	}
	return nil
}

// ---------- Scanning ----------

func scanActivity(scanner rowScanner) (Activity, error) {
	var item Activity
	err := scanner.Scan(&item.ID, &item.Name, &item.Color, &item.IsArchived, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func scanVariant(scanner rowScanner) (Variant, error) {
	var item Variant
	err := scanner.Scan(&item.ID, &item.ActivityID, &item.Name, &item.IsBackground, &item.IsArchived, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func scanEntry(scanner rowScanner) (Entry, error) {
	var item Entry
	err := scanner.Scan(&item.ID, &item.VariantID, &item.BackgroundVariantID, &item.StartAt, &item.EndAt, &item.CreatedAt, &item.UpdatedAt)
	return item, err
}

func collectRows[T any](rows *sql.Rows, scan func(rowScanner) (T, error), what string) ([]T, error) {
	defer rows.Close()
	result := make([]T, 0)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", what, err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s: %w", what, err)
	}
	return result, nil
}

// scanOne returns nil, nil when the row does not exist.
func scanOne[T any](row *sql.Row, scan func(rowScanner) (T, error), what string) (*T, error) {
	item, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", what, err)
	}
	return &item, nil
}

func lastInsertID(result sql.Result, what string) (int64, error) {
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("%s last insert id: %w", what, err)
	}
	return id, nil
}

func requireChangedRow(result sql.Result, what string) error {
	changedRows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s rows affected: %w", what, err)
	}
	if changedRows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func boolToInt64(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
