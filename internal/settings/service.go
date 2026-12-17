package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"megaapp-back/internal/platform/idempotency"
)

const (
	NamespaceCore    = "core"
	NamespaceFood    = "food"
	NamespaceMoney   = "money"
	NamespaceMetrics = "metrics"
)

var ErrInvalidNamespace = errors.New("invalid settings namespace")
var ErrInvalidSettingPayload = errors.New("invalid settings payload")

//                                                                          CORE

// PaletteTuning is the user's default lightness and saturation (0-100) for chart category colors
// in one theme; a category's own values win over it. A nil pointer in CoreSettings means "use the
// frontend's built-in defaults".
type PaletteTuning struct {
	Lightness  int64 `json:"lightness"`
	Saturation int64 `json:"saturation"`
}

// Language is the user's interface language choice. LanguageAuto leaves the pick to the frontend
// (the first supported language among the browser's preferred ones, else English); the backend
// itself never translates anything.
type Language string

const (
	LanguageAuto Language = "auto"
	LanguageEn   Language = "en"
	LanguageRu   Language = "ru"
)

func (l *Language) UnmarshalJSON(data []byte) error {
	return unmarshalEnum(data, l, LanguageAuto, LanguageEn, LanguageRu)
}

// DateFormat is the order of day, month and year in dates, independent of the language:
// 31.12.2026, 12/31/2026 or 2026-12-31.
type DateFormat string

const (
	DateFormatDMY DateFormat = "dmy"
	DateFormatMDY DateFormat = "mdy"
	DateFormatYMD DateFormat = "ymd"
)

func (f *DateFormat) UnmarshalJSON(data []byte) error {
	return unmarshalEnum(data, f, DateFormatDMY, DateFormatMDY, DateFormatYMD)
}

// TimeFormat is the clock in times, independent of the language: 14:05 or 2:05 PM.
type TimeFormat string

const (
	TimeFormat24h TimeFormat = "24h"
	TimeFormat12h TimeFormat = "12h"
)

func (f *TimeFormat) UnmarshalJSON(data []byte) error {
	return unmarshalEnum(data, f, TimeFormat24h, TimeFormat12h)
}

// unmarshalEnum accepts only one of the allowed values, so both the whitelist and the round-trip
// validation of Put refuse anything else like any other malformed field.
func unmarshalEnum[T ~string](data []byte, target *T, allowed ...T) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !slices.Contains(allowed, T(value)) {
		return fmt.Errorf("unknown value %q, want one of %q", value, allowed)
	}
	*target = T(value)
	return nil
}

type CoreSettings struct {
	SelectedChapterFood  bool           `json:"selectedChapterFood"`
	SelectedChapterMoney bool           `json:"selectedChapterMoney"`
	SelectedChapterTime  bool           `json:"selectedChapterTime"`
	ChartPaletteLight    *PaletteTuning `json:"chartPaletteLight"`
	ChartPaletteDark     *PaletteTuning `json:"chartPaletteDark"`
	Language             Language       `json:"language"`
	DateFormat           DateFormat     `json:"dateFormat"`
	TimeFormat           TimeFormat     `json:"timeFormat"`
}

func defaultCoreSettings() *CoreSettings {
	return &CoreSettings{Language: LanguageAuto, DateFormat: DateFormatDMY, TimeFormat: TimeFormat24h}
}

//                                                                          FOOD

type SavedFoodStatsDateRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type ProductHistoryPreset struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Products []int64 `json:"products"`
}

// ProductHistoryPresets validates itself while decoding, like the enums above, so both the
// whitelist and the round-trip validation of Put refuse a malformed list.
type ProductHistoryPresets []ProductHistoryPreset

func (p *ProductHistoryPresets) UnmarshalJSON(data []byte) error {
	const (
		maxProducts   = 20 // Matches the product history endpoint.
		maxNameLength = 80
		maxProductID  = 1<<53 - 1 // The browser stores IDs as JavaScript numbers.
	)

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var presets []ProductHistoryPreset
	if err := decoder.Decode(&presets); err != nil {
		return err
	}

	ids := make(map[string]struct{}, len(presets))
	for _, preset := range presets {
		name := strings.TrimSpace(preset.Name)
		if strings.TrimSpace(preset.ID) == "" || name == "" || utf8.RuneCountInString(name) > maxNameLength {
			return errors.New("invalid product history preset ID or name")
		}
		if _, exists := ids[preset.ID]; exists {
			return errors.New("duplicate product history preset ID")
		}
		ids[preset.ID] = struct{}{}
		if len(preset.Products) == 0 || len(preset.Products) > maxProducts {
			return errors.New("invalid product history preset size")
		}
		products := make(map[int64]struct{}, len(preset.Products))
		for _, id := range preset.Products {
			_, exists := products[id]
			if id <= 0 || id > maxProductID || exists {
				return errors.New("invalid or duplicate product ID in product history preset")
			}
			products[id] = struct{}{}
		}
	}
	*p = presets
	return nil
}

type FoodSettings struct {
	Height                   *int64                   `json:"height"`
	StatsDateRange           *SavedFoodStatsDateRange `json:"statsDateRange"`
	StatsTopProductsMetric   string                   `json:"statsTopProductsMetric"`
	StatsAccordionOpenBlocks []string                 `json:"statsAccordionOpenBlocks"`
	StatsWeightBmiBands      bool                     `json:"statsWeightBmiBands"`
	ProductHistoryPresets    ProductHistoryPresets    `json:"productHistoryPresets"`
}

func defaultFoodSettings() *FoodSettings {
	return &FoodSettings{
		StatsTopProductsMetric:   "kcal",
		StatsAccordionOpenBlocks: []string{"streak", "milestones", "charts", "topProducts"},
		StatsWeightBmiBands:      true,
		ProductHistoryPresets:    ProductHistoryPresets{},
	}
}

//                                                                         MONEY

type ExpenseChartYMaxSetting struct {
	RawValue       string `json:"rawValue"`
	CurrencyTicker string `json:"currencyTicker"`
}

type MoneySettings struct {
	DisplayCurrency          string                   `json:"displayCurrency"`
	ChartRangeStart          *string                  `json:"chartRangeStart"`
	ChartRangeEnd            *string                  `json:"chartRangeEnd"`
	ExpenseChartYMax         *ExpenseChartYMaxSetting `json:"expenseChartYMax"`
	ConvertToUnifiedCurrency bool                     `json:"convertToUnifiedCurrency"`
	EnabledCategoryIds       []int64                  `json:"enabledCategoryIds"`
	IncomeEnabledCategoryIds []int64                  `json:"incomeEnabledCategoryIds"`
	LinkTransactionsToCharts bool                     `json:"linkTransactionsToCharts"`
	YearlyMode               bool                     `json:"yearlyMode"`
	ShowByAccount            bool                     `json:"showByAccount"`
	SuspensionFilter         string                   `json:"suspensionFilter"`
	DisabledAccountIds       []int64                  `json:"disabledAccountIds"`
}

func defaultMoneySettings() *MoneySettings {
	return &MoneySettings{
		DisplayCurrency:          "RUB",
		EnabledCategoryIds:       []int64{},
		IncomeEnabledCategoryIds: []int64{},
		SuspensionFilter:         "all",
		DisabledAccountIds:       []int64{},
	}
}

//                                                                        METRICS

type CardSize struct {
	WidthPx          float64 `json:"widthPx"`
	HeightPx         float64 `json:"heightPx"`
	ExpandedHeightPx float64 `json:"expandedHeightPx"`
}

type SeverityThresholds struct {
	WarnAfterSeconds  float64 `json:"warnAfterSeconds"`
	ErrorAfterSeconds float64 `json:"errorAfterSeconds"`
}

type ServiceCustomLabel struct {
	Short string `json:"short"`
	Long  string `json:"long"`
}

// UnmarshalJSON also accepts the pre-existing plain-string shape ({"svc": "Label"}), which is
// what every already-stored row has today — there's real production data in this exact shape.
// A bare string becomes both Short and Long; the next time this namespace is saved it's
// persisted back out in the new {short, long} shape via the default struct marshaling.
func (l *ServiceCustomLabel) UnmarshalJSON(data []byte) error {
	var legacy string
	if err := json.Unmarshal(data, &legacy); err == nil {
		l.Short = legacy
		l.Long = legacy
		return nil
	}

	type shape ServiceCustomLabel
	var v shape
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*l = ServiceCustomLabel(v)
	return nil
}

type MetricsSettings struct {
	CardSize                  CardSize                      `json:"cardSize"`
	SyncCrosshairEnabled      bool                          `json:"syncCrosshairEnabled"`
	DashboardSelection        map[string]map[string]float64 `json:"dashboardSelection"`
	DashboardServiceSelection map[string]float64            `json:"dashboardServiceSelection"`
	MetricChartModeOverrides  map[string]map[string]string  `json:"metricChartModeOverrides"`
	SeverityThresholds        map[string]SeverityThresholds `json:"severityThresholds"`
	ServiceHeaderVisibility   map[string]bool               `json:"serviceHeaderVisibility"`
	ServiceCustomLabels       map[string]ServiceCustomLabel `json:"serviceCustomLabels"`
	AnomalyCorridorPercent    float64                       `json:"anomalyCorridorPercent"`
}

func defaultMetricsSettings() *MetricsSettings {
	return &MetricsSettings{
		CardSize:                  CardSize{WidthPx: 304, HeightPx: 112, ExpandedHeightPx: 400},
		DashboardSelection:        map[string]map[string]float64{},
		DashboardServiceSelection: map[string]float64{},
		MetricChartModeOverrides:  map[string]map[string]string{},
		SeverityThresholds:        map[string]SeverityThresholds{},
		ServiceHeaderVisibility:   map[string]bool{},
		ServiceCustomLabels:       map[string]ServiceCustomLabel{},
		AnomalyCorridorPercent:    95,
	}
}

//                                                                       REGISTRY

// namespaceDescriptor bundles what the generic Get/Put mechanism needs to know about one
// namespace: its Go shape (for whitelist + round-trip validation) and its default values.
type namespaceDescriptor struct {
	newStruct func() any
	defaults  func() any
}

var namespaceDescriptors = map[string]namespaceDescriptor{
	NamespaceCore: {
		newStruct: func() any { return &CoreSettings{} },
		defaults:  func() any { return defaultCoreSettings() },
	},
	NamespaceFood: {
		newStruct: func() any { return &FoodSettings{} },
		defaults:  func() any { return defaultFoodSettings() },
	},
	NamespaceMoney: {
		newStruct: func() any { return &MoneySettings{} },
		defaults:  func() any { return defaultMoneySettings() },
	},
	NamespaceMetrics: {
		newStruct: func() any { return &MetricsSettings{} },
		defaults:  func() any { return defaultMetricsSettings() },
	},
}

func IsValidNamespace(namespace string) bool {
	_, ok := namespaceDescriptors[namespace]
	return ok
}

//                                                                        SERVICE

type Service struct {
	repo        *Repository
	idempotency *idempotency.Store
}

func NewService(repo *Repository, idempotencyStore *idempotency.Store) *Service {
	return &Service{repo: repo, idempotency: idempotencyStore}
}

// Get returns a namespace's settings as JSON, with the stored payload merged onto that
// namespace's defaults (a field never saved before falls back to its default, not null).
func (s *Service) Get(ctx context.Context, userID int64, namespace string) (json.RawMessage, error) {
	descriptor, ok := namespaceDescriptors[namespace]
	if !ok {
		return nil, ErrInvalidNamespace
	}

	stored, err := s.repo.Get(ctx, userID, namespace)
	if err != nil {
		return nil, err
	}

	result := descriptor.defaults()
	if stored != "" {
		if err := json.Unmarshal([]byte(stored), result); err != nil {
			return nil, fmt.Errorf("unmarshal stored %s settings: %w", namespace, err)
		}
	}

	return json.Marshal(result)
}

// GetWithProfile is Get plus, for the core namespace only, the read-only userName/isUserAdmin
// fields. Those live on the users table (identity/authorization, not a setting) and are merged
// in here rather than ever being part of CoreSettings — see the backend plan for why.
func (s *Service) GetWithProfile(ctx context.Context, userID int64, namespace string, fallbackUserName string) (json.RawMessage, error) {
	raw, err := s.Get(ctx, userID, namespace)
	if err != nil {
		return nil, err
	}
	if namespace != NamespaceCore {
		return raw, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("unmarshal core settings: %w", err)
	}

	isAdmin, userName, err := s.repo.GetUserAdminAndName(ctx, userID)
	if err != nil {
		return nil, err
	}
	if userName == "" {
		userName = fallbackUserName
	}

	userNameJSON, err := json.Marshal(userName)
	if err != nil {
		return nil, fmt.Errorf("marshal userName: %w", err)
	}
	isAdminJSON, err := json.Marshal(isAdmin)
	if err != nil {
		return nil, fmt.Errorf("marshal isUserAdmin: %w", err)
	}
	fields["userName"] = userNameJSON
	fields["isUserAdmin"] = isAdminJSON

	return json.Marshal(fields)
}

// Put merges 1..N top-level fields into a namespace, validated against that namespace's struct
// twice: once against exactly the incoming fields (strict — rejects any field name the struct
// doesn't declare, closing off smuggling something like isUserAdmin through the generic merge),
// and once against the full merged payload after merge (permissive on unrelated stored keys —
// a field a namespace no longer declares, e.g. after being reclassified to local-only on the
// frontend, just sits unread — but still strict on type for every field the struct does declare).
// Idempotent via the same operationId mechanism as every other write path (plan 20, Pattern A):
// BeginTx → Find → merge+validate → Record → Commit, all in one transaction.
func (s *Service) Put(ctx context.Context, userID int64, namespace string, operationID string, fields map[string]json.RawMessage) (bool, int64, error) {
	descriptor, ok := namespaceDescriptors[namespace]
	if !ok {
		return false, 0, ErrInvalidNamespace
	}
	if len(fields) == 0 {
		return false, 0, ErrInvalidSettingPayload
	}
	if err := validateWhitelist(descriptor, fields); err != nil {
		return false, 0, err
	}

	tx, err := s.idempotency.BeginTx(ctx)
	if err != nil {
		return false, 0, err
	}

	if _, found, err := s.idempotency.Find(ctx, tx, userID, operationID); err != nil {
		_ = tx.Rollback()
		return false, 0, err
	} else if found {
		_ = tx.Rollback()
		return false, 0, nil
	}

	merged, updatedAtMillis, err := s.repo.MergeFields(ctx, tx, userID, namespace, fields)
	if err != nil {
		_ = tx.Rollback()
		return false, 0, err
	}
	if err := validateRoundTrip(descriptor, merged); err != nil {
		_ = tx.Rollback()
		return false, 0, err
	}

	if err := s.idempotency.Record(ctx, tx, userID, operationID, "{}"); err != nil {
		_ = tx.Rollback()
		return false, 0, err
	}
	if err := tx.Commit(); err != nil {
		return false, 0, fmt.Errorf("commit settings update: %w", err)
	}

	return true, updatedAtMillis, nil
}

func validateWhitelist(descriptor namespaceDescriptor, fields map[string]json.RawMessage) error {
	if err := rejectNullForNonPointerFields(descriptor, fields); err != nil {
		return err
	}

	raw, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("marshal input fields: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(descriptor.newStruct()); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettingPayload, err)
	}

	return nil
}

// encoding/json silently ignores a JSON `null` when unmarshaling into a non-pointer field —
// the field is just left at its zero value, no error. That means {"selectedChapterFood":null}
// would otherwise sail through both DisallowUnknownFields() above and the round-trip check below,
// and MergeFields would write the literal JSON null into the stored payload instead of a real
// bool/string/slice. Only fields declared as a pointer in the namespace struct (e.g. `height
// *int64`) are meant to accept null — reject it everywhere else before it ever reaches storage.
func rejectNullForNonPointerFields(descriptor namespaceDescriptor, fields map[string]json.RawMessage) error {
	structType := reflect.TypeOf(descriptor.newStruct()).Elem()
	nonPointerFields := make(map[string]bool, structType.NumField())
	for field := range structType.Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		nonPointerFields[name] = field.Type.Kind() != reflect.Pointer
	}

	for key, raw := range fields {
		if string(raw) == "null" && nonPointerFields[key] {
			return fmt.Errorf("%w: field %q cannot be null", ErrInvalidSettingPayload, key)
		}
	}

	return nil
}

func validateRoundTrip(descriptor namespaceDescriptor, mergedJSON string) error {
	if err := json.Unmarshal([]byte(mergedJSON), descriptor.newStruct()); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettingPayload, err)
	}
	return nil
}
