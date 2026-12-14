package timetrack

type Activity struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Color      string `json:"color"`
	IsArchived bool   `json:"isArchived"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

type Variant struct {
	ID           int64  `json:"id"`
	ActivityID   int64  `json:"activityId"`
	Name         string `json:"name"`
	IsBackground bool   `json:"isBackground"`
	IsArchived   bool   `json:"isArchived"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// Entry: the variant is what was done; its activity (grouping, color) comes from the variant.
type Entry struct {
	ID                  int64  `json:"id"`
	VariantID           int64  `json:"variantId"`
	BackgroundVariantID *int64 `json:"backgroundVariantId"`
	StartAt             string `json:"startAt"`
	EndAt               string `json:"endAt"`
	CreatedAt           string `json:"createdAt"`
	UpdatedAt           string `json:"updatedAt"`
}

type Catalog struct {
	Activities []Activity `json:"activities"`
	Variants   []Variant  `json:"variants"`
}

type ActivityInput struct {
	Name       string `json:"name"`
	Color      string `json:"color"`
	IsArchived bool   `json:"isArchived"`
}

// CreatedActivity is what creating an activity makes: the activity and its first variant.
type CreatedActivity struct {
	ID        int64 `json:"id"`
	VariantID int64 `json:"variantId"`
}

type VariantInput struct {
	ActivityID   int64  `json:"activityId"`
	Name         string `json:"name"`
	IsBackground bool   `json:"isBackground"`
	IsArchived   bool   `json:"isArchived"`
}

// EntrySelection is what the picker chooses: a variant, and optionally a background variant
// running alongside.
type EntrySelection struct {
	VariantID           int64  `json:"variantId"`
	BackgroundVariantID *int64 `json:"backgroundVariantId"`
}

type EntryTime struct {
	StartAt string `json:"startAt"`
	EndAt   string `json:"endAt"`
}

type EntryInput struct {
	EntrySelection
	EntryTime
}
