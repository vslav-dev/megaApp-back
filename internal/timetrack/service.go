package timetrack

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"megaapp-back/internal/httpx/legacy"
	platformclock "megaapp-back/internal/platform/clock"
	"megaapp-back/internal/platform/idempotency"
)

// Catalog errors the frontend tells apart, each with its stable code.
const (
	ErrorCodeVariantLastOfActivity legacy.ErrorCode = "variant_last_of_activity"
	ErrorCodeVariantInUse          legacy.ErrorCode = "variant_in_use"
)

var (
	errVariantLastOfActivity = legacy.NewCodedError(legacy.ErrorKindConflict, ErrorCodeVariantLastOfActivity, "An activity keeps at least one variant: rename this one or archive the activity")
	errVariantInUse          = legacy.NewCodedError(legacy.ErrorKindConflict, ErrorCodeVariantInUse, "Variant is used by existing entries, archive it instead")
)

type Service struct {
	repo        *Repository
	idempotency *idempotency.Store
	clock       platformclock.Clock
}

func NewService(repo *Repository, idempotencyStore *idempotency.Store) *Service {
	return NewServiceWithClock(repo, idempotencyStore, platformclock.NewRealClock())
}

func NewServiceWithClock(repo *Repository, idempotencyStore *idempotency.Store, appClock platformclock.Clock) *Service {
	if appClock == nil {
		appClock = platformclock.NewRealClock()
	}
	return &Service{repo: repo, idempotency: idempotencyStore, clock: appClock}
}

func (s *Service) now() string {
	return s.clock.Now().UTC().Format(time.RFC3339)
}

// ---------- Catalog ----------

func (s *Service) GetCatalog(ctx context.Context, userID int64) (Catalog, error) {
	return s.repo.GetCatalog(ctx, userID)
}

// ---------- Activity ----------

// CreateActivity also creates the activity's first variant, named like it: an entry is always a
// variant, so an activity without one could never be chosen.
func (s *Service) CreateActivity(ctx context.Context, userID int64, input ActivityInput) (CreatedActivity, error) {
	normalized, err := validateActivityInput(input)
	if err != nil {
		return CreatedActivity{}, err
	}
	now := s.now()
	var created CreatedActivity
	err = s.inWriteTx(ctx, func(tx *sql.Tx) error {
		if created.ID, err = s.repo.CreateActivity(ctx, tx, userID, normalized, now); err != nil {
			return err
		}
		created.VariantID, err = s.repo.CreateVariant(ctx, tx, userID, VariantInput{ActivityID: created.ID, Name: normalized.Name}, now)
		return err
	})
	if err != nil {
		return CreatedActivity{}, err
	}
	return created, nil
}

func (s *Service) UpdateActivity(ctx context.Context, userID int64, id int64, input ActivityInput) error {
	if err := s.ensureActivityExists(ctx, userID, id); err != nil {
		return err
	}
	normalized, err := validateActivityInput(input)
	if err != nil {
		return err
	}
	return s.repo.UpdateActivity(ctx, userID, id, normalized, s.now())
}

func (s *Service) ensureActivityExists(ctx context.Context, userID int64, id int64) error {
	activity, err := s.repo.GetActivityByID(ctx, userID, id)
	if err != nil {
		return err
	}
	if activity == nil {
		return legacy.NewError(legacy.ErrorKindNotFound, "Activity not found")
	}
	return nil
}

// ---------- Variant ----------

func (s *Service) CreateVariant(ctx context.Context, userID int64, input VariantInput) (int64, error) {
	normalized, err := validateVariantInput(input)
	if err != nil {
		return 0, err
	}
	if err := s.ensureActivityExists(ctx, userID, normalized.ActivityID); err != nil {
		return 0, err
	}
	var id int64
	err = s.inWriteTx(ctx, func(tx *sql.Tx) error {
		id, err = s.repo.CreateVariant(ctx, tx, userID, normalized, s.now())
		return err
	})
	return id, err
}

func (s *Service) UpdateVariant(ctx context.Context, userID int64, id int64, input VariantInput) error {
	existing, err := s.requireVariant(ctx, userID, id)
	if err != nil {
		return err
	}
	normalized, err := validateVariantInput(input)
	if err != nil {
		return err
	}
	if normalized.ActivityID != existing.ActivityID {
		return legacy.NewError(legacy.ErrorKindValidation, "A variant cannot move to another activity")
	}
	return s.repo.UpdateVariant(ctx, userID, id, normalized, s.now())
}

func (s *Service) DeleteVariant(ctx context.Context, userID int64, id int64) error {
	variant, err := s.requireVariant(ctx, userID, id)
	if err != nil {
		return err
	}
	siblings, err := s.repo.CountVariantsOfActivity(ctx, userID, variant.ActivityID)
	if err != nil {
		return err
	}
	if siblings <= 1 {
		return errVariantLastOfActivity
	}
	usedCount, err := s.repo.CountEntriesUsingVariant(ctx, id)
	if err != nil {
		return err
	}
	if usedCount > 0 {
		return errVariantInUse
	}
	return s.repo.DeleteVariant(ctx, userID, id)
}

func (s *Service) requireVariant(ctx context.Context, userID int64, id int64) (*Variant, error) {
	variant, err := s.repo.GetVariantByID(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if variant == nil {
		return nil, legacy.NewError(legacy.ErrorKindNotFound, "Variant not found")
	}
	return variant, nil
}

// ---------- Entry ----------

func (s *Service) GetEntries(ctx context.Context, userID int64, start *string) ([]Entry, error) {
	return s.repo.ListEntries(ctx, userID, start)
}

// Entry writes come from the frontend sync engine, which retries with the same operationId.
// Every entry write is: replayed (an already-applied operationId returns its recorded result and
// nothing else runs — the entry may have been changed or deleted since by an operation that
// already subsumes it), then validated through the read pool, then written by recordOnce.

func (s *Service) replayed(ctx context.Context, userID int64, operationID string) (string, bool, error) {
	tx, err := s.idempotency.BeginTx(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback() }()
	return s.idempotency.Find(ctx, tx, userID, operationID)
}

// inWriteTx runs write in one transaction on the single write connection and commits it.
func (s *Service) inWriteTx(ctx context.Context, write func(tx *sql.Tx) error) error {
	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := write(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit time write: %w", err)
	}
	return nil
}

// recordOnce runs write and records its result under operationID in one transaction on the
// single write connection, which also serializes the overlap check with the insert/update.
func (s *Service) recordOnce(ctx context.Context, userID int64, operationID string, write func(tx *sql.Tx) (any, error)) (string, error) {
	tx, err := s.idempotency.BeginTx(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	result, err := write(tx)
	if err != nil {
		return "", err
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("encode entry write result: %w", err)
	}
	if err := s.idempotency.Record(ctx, tx, userID, operationID, string(resultJSON)); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit entry write: %w", err)
	}
	return string(resultJSON), nil
}

type createdEntry struct {
	ID int64 `json:"id"`
}

func (s *Service) CreateEntry(ctx context.Context, userID int64, operationID string, input EntryInput) (int64, error) {
	resultJSON, found, err := s.replayed(ctx, userID, operationID)
	if err != nil {
		return 0, err
	}
	if !found {
		entryTime, err := validateEntryTime(input.EntryTime)
		if err != nil {
			return 0, err
		}
		if err := s.validateEntrySelection(ctx, userID, input.EntrySelection); err != nil {
			return 0, err
		}
		resultJSON, err = s.recordOnce(ctx, userID, operationID, func(tx *sql.Tx) (any, error) {
			id, err := s.repo.CreateEntry(ctx, tx, userID, EntryInput{EntrySelection: input.EntrySelection, EntryTime: entryTime}, s.now())
			if err != nil {
				return nil, translateEntryWriteError(err)
			}
			return createdEntry{ID: id}, nil
		})
		if err != nil {
			return 0, err
		}
	}

	var created createdEntry
	if err := json.Unmarshal([]byte(resultJSON), &created); err != nil {
		return 0, fmt.Errorf("decode entry create result: %w", err)
	}
	return created.ID, nil
}

func (s *Service) UpdateEntryTime(ctx context.Context, userID int64, operationID string, entryID int64, input EntryTime) error {
	_, found, err := s.replayed(ctx, userID, operationID)
	if err != nil || found {
		return err
	}
	entryTime, err := validateEntryTime(input)
	if err != nil {
		return err
	}
	if err := s.ensureEntryExists(ctx, userID, entryID); err != nil {
		return err
	}
	_, err = s.recordOnce(ctx, userID, operationID, func(tx *sql.Tx) (any, error) {
		if err := s.repo.UpdateEntryTime(ctx, tx, userID, entryID, entryTime, s.now()); err != nil {
			return nil, translateEntryWriteError(err)
		}
		return struct{}{}, nil
	})
	return err
}

func (s *Service) UpdateEntrySelection(ctx context.Context, userID int64, operationID string, entryID int64, input EntrySelection) error {
	_, found, err := s.replayed(ctx, userID, operationID)
	if err != nil || found {
		return err
	}
	if err := s.validateEntrySelection(ctx, userID, input); err != nil {
		return err
	}
	if err := s.ensureEntryExists(ctx, userID, entryID); err != nil {
		return err
	}
	_, err = s.recordOnce(ctx, userID, operationID, func(tx *sql.Tx) (any, error) {
		return struct{}{}, s.repo.UpdateEntrySelection(ctx, tx, userID, entryID, input, s.now())
	})
	return err
}

func (s *Service) DeleteEntry(ctx context.Context, userID int64, operationID string, entryID int64) error {
	_, found, err := s.replayed(ctx, userID, operationID)
	if err != nil || found {
		return err
	}
	if err := s.ensureEntryExists(ctx, userID, entryID); err != nil {
		return err
	}
	_, err = s.recordOnce(ctx, userID, operationID, func(tx *sql.Tx) (any, error) {
		return struct{}{}, s.repo.DeleteEntry(ctx, tx, userID, entryID)
	})
	return err
}

func (s *Service) ensureEntryExists(ctx context.Context, userID int64, entryID int64) error {
	existing, err := s.repo.GetEntryByID(ctx, userID, entryID)
	if err != nil {
		return err
	}
	if existing == nil {
		return legacy.NewError(legacy.ErrorKindNotFound, "Entry not found")
	}
	return nil
}

// validateEntrySelection: the variant exists, the background variant is marked as background and
// is not the variant itself, and nothing chosen (nor its activity) is archived. Everything is looked up by userID, so
// another user's ids read as missing.
func (s *Service) validateEntrySelection(ctx context.Context, userID int64, selection EntrySelection) error {
	if selection.VariantID <= 0 {
		return missingFieldsError("variantId")
	}
	if _, err := s.selectableVariant(ctx, userID, selection.VariantID); err != nil {
		return err
	}

	if selection.BackgroundVariantID != nil {
		if *selection.BackgroundVariantID == selection.VariantID {
			return legacy.NewError(legacy.ErrorKindValidation, "A variant cannot be its own background")
		}
		background, err := s.selectableVariant(ctx, userID, *selection.BackgroundVariantID)
		if err != nil {
			return err
		}
		if !background.IsBackground {
			return legacy.NewError(legacy.ErrorKindValidation, fmt.Sprintf("Variant %q is not a background variant", background.Name))
		}
	}
	return nil
}

func (s *Service) selectableVariant(ctx context.Context, userID int64, id int64) (*Variant, error) {
	variant, err := s.repo.GetVariantByID(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if variant == nil {
		return nil, legacy.NewError(legacy.ErrorKindValidation, fmt.Sprintf("Variant %d not found", id))
	}
	if variant.IsArchived {
		return nil, legacy.NewError(legacy.ErrorKindValidation, fmt.Sprintf("Variant %q is archived", variant.Name))
	}
	activity, err := s.repo.GetActivityByID(ctx, userID, variant.ActivityID)
	if err != nil {
		return nil, err
	}
	if activity == nil || activity.IsArchived {
		return nil, legacy.NewError(legacy.ErrorKindValidation, fmt.Sprintf("Activity of variant %q is archived", variant.Name))
	}
	return variant, nil
}

func translateEntryWriteError(err error) error {
	if errors.Is(err, ErrOverlap) {
		return legacy.NewError(legacy.ErrorKindConflict, "Entry overlaps an existing entry")
	}
	return err
}

func validateEntryTime(input EntryTime) (EntryTime, error) {
	var missing []string
	if input.StartAt == "" {
		missing = append(missing, "startAt")
	}
	if input.EndAt == "" {
		missing = append(missing, "endAt")
	}
	if len(missing) > 0 {
		return EntryTime{}, missingFieldsError(missing...)
	}
	if input.EndAt <= input.StartAt {
		return EntryTime{}, legacy.NewError(legacy.ErrorKindValidation, "endAt must be after startAt")
	}
	return input, nil
}

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validateActivityInput(input ActivityInput) (ActivityInput, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return ActivityInput{}, missingFieldsError("name")
	}
	if !colorPattern.MatchString(input.Color) {
		return ActivityInput{}, legacy.NewError(legacy.ErrorKindValidation, "color must be a #RRGGBB hex value")
	}
	return ActivityInput{Name: name, Color: input.Color, IsArchived: input.IsArchived}, nil
}

func validateVariantInput(input VariantInput) (VariantInput, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return VariantInput{}, missingFieldsError("name")
	}
	if input.ActivityID <= 0 {
		return VariantInput{}, missingFieldsError("activityId")
	}
	input.Name = name
	return input, nil
}

func missingFieldsError(fields ...string) error {
	return legacy.NewError(legacy.ErrorKindValidation, fmt.Sprintf("Missing required fields: %s", strings.Join(fields, ", ")))
}
