package worklogs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

var (
	ErrNotFound              = errors.New("worklog not found")
	ErrIssueMetadataNotFound = errors.New("issue metadata not found")
	ErrValidation            = errors.New("validation failed")
	ErrConflict              = errors.New("worklog conflict")
	ErrPlacementChanged      = errors.New("automatic placement changed")
	issueKeyPattern          = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[1-9][0-9]*$`)
	issuePrefixPattern       = regexp.MustCompile(`^[A-Z][A-Z0-9]*$`)
)

const (
	dateSelectorFormatMessage   = "date must use YYYY-MM-DD, today, yesterday, tomorrow, mon, tue, wed, thu, fri, sat, sun, +Nd, or -Nd"
	localTimestampFormatMessage = "started must use YYYY-MM-DDTHH:MM, todayTHH:MM, yesterdayTHH:MM, tomorrowTHH:MM, monTHH:MM, tueTHH:MM, wedTHH:MM, thuTHH:MM, friTHH:MM, satTHH:MM, sunTHH:MM, +NdTHH:MM, or -NdTHH:MM (time must use HH:MM, e.g. 09:00)"
	timeClockFormatMessage      = "time must use HH:MM, e.g. 09:00"
	startedUTCFormatMessage     = "started_utc must use RFC3339 UTC, e.g. 2026-05-14T09:00:00Z"
	sqliteQueryBatchSize        = 900
)

func IsValidIssueKey(value string) bool {
	return issueKeyPattern.MatchString(value)
}

func DisplayIssueKey(value string) string {
	if value == "" {
		return "Unassigned"
	}
	return value
}

func IsValidIssuePrefix(value string) bool {
	return issuePrefixPattern.MatchString(value)
}

func NormalizeDescription(value string) (string, error) {
	return normalizeDescription(value)
}

// NormalizeCoreFields applies the canonical issue, duration, and description
// rules shared by worklog creation and reusable preset definitions.
func NormalizeCoreFields(cfg config.EffectiveConfig, issueKey, duration, description string) (LocalWorklog, error) {
	return buildAddBaseCandidate(cfg, issueKey, duration, description)
}

// ResolveLocalDateAt resolves one supported date value in the effective local
// timezone. The returned value is normalized to the selected local date.
func ResolveLocalDateAt(cfg config.EffectiveConfig, value string, now func() time.Time) (time.Time, error) {
	resolved, err := parseDateSelectorAt(value, cfg.Location, now)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(resolved.Year(), resolved.Month(), resolved.Day(), 0, 0, 0, 0, cfg.Location), nil
}

type LocalWorklog struct {
	ID              string
	IssueKey        string
	StartedAtUTC    time.Time
	DurationSeconds int
	Description     string
	Metadata        Metadata
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Revision        int64
}

type DeleteResult struct {
	ID        string
	TrashID   string
	IssueKey  string
	DeletedAt time.Time
}

type DeleteMapping struct {
	ID      string
	TrashID string
}

type ListFilters struct {
	Unassigned    bool
	Issue         string
	IssuePrefix   string
	Epic          *string
	Today         bool
	Yesterday     bool
	Tomorrow      bool
	Monday        bool
	Tuesday       bool
	Wednesday     bool
	Thursday      bool
	Friday        bool
	Saturday      bool
	Sunday        bool
	CurrentWeek   bool
	LastWeek      bool
	CurrentMonth  bool
	LastMonth     bool
	From          string
	To            string
	WeekOffset    int
	WeekOffsetSet bool
	Fields        []string
	Metadata      *MetadataFilter
}

type DeleteFilters struct {
	ListFilters
	CreatedWithin string
}

type SearchInput struct {
	Query string
	ListFilters
}

type EffectiveFilters struct {
	Unassigned  bool
	IssueKey    *string
	IssuePrefix *string
	Epic        *string
	From        *time.Time
	To          *time.Time
	Timezone    string
	Fields      []string
	Metadata    *MetadataFilter
}

type EffectiveDeleteFilters struct {
	EffectiveFilters
	CreatedFrom *time.Time
	CreatedTo   *time.Time
}

type AddInput struct {
	IssueKey          string
	Started           string
	StartedUTC        string
	Fit               bool
	Fill              bool
	Overtime          bool
	Today             bool
	Yesterday         bool
	Tomorrow          bool
	Monday            bool
	Tuesday           bool
	Wednesday         bool
	Thursday          bool
	Friday            bool
	Saturday          bool
	Sunday            bool
	CurrentWeek       bool
	LastWeek          bool
	CurrentMonth      bool
	LastMonth         bool
	From              string
	To                string
	WeekOffset        int
	WeekOffsetSet     bool
	DayStart          string
	DayEnd            string
	Lunch             string
	NoLunch           bool
	Duration          string
	Description       string
	Metadata          Metadata
	Force             bool
	ExpectedPlacement []PlacementExpectation
	IfMatch           string
}

type PlacementExpectation struct {
	StartedAtUTC    time.Time
	DurationSeconds int
}

type AddResult struct {
	DryRun      bool
	Records     []LocalWorklog
	ReviewToken string
}

type PatchInput struct {
	IssueKey         *string
	Started          *string
	StartedUTC       *string
	Duration         *string
	Description      *string
	Metadata         *Metadata
	Force            bool
	ExpectedRevision int64
}

type DeleteBatchResult struct {
	Filters EffectiveDeleteFilters
	Items   []LocalWorklog
	Deleted []DeleteMapping
	DryRun  bool
}

type DeleteExpectation struct {
	ID       string
	Revision int64
}

type ConflictDetail struct {
	Reason             string      `json:"reason"`
	Attempted          RecordView  `json:"attempted"`
	ConflictingIDs     []string    `json:"conflicting_ids"`
	ConflictingWindows [][2]string `json:"conflicting_windows,omitempty"`
}

type ValidationIssue struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type RecordView struct {
	ID              string `json:"id,omitempty"`
	IssueKey        string `json:"issue_key"`
	StartedAt       string `json:"started_at"`
	StartedAtUTC    string `json:"started_at_utc"`
	DurationSeconds int    `json:"duration_seconds"`
	Description     string `json:"description"`
}

type ValidationError struct {
	Issues   []ValidationIssue
	Conflict *ConflictDetail
}

func (e ValidationError) Error() string {
	if e.Conflict != nil {
		return "worklog conflict"
	}
	if len(e.Issues) == 0 {
		return "validation failed"
	}
	return e.Issues[0].Message
}

func (e ValidationError) Unwrap() error {
	if e.Conflict != nil {
		return ErrConflict
	}
	return ErrValidation
}

type Service struct {
	store *sqlitestore.Store
	now   func() time.Time
}

func NewService(store *sqlitestore.Store) *Service {
	return &Service{
		store: store,
		now:   time.Now,
	}
}

func (s *Service) List(ctx context.Context, cfg config.EffectiveConfig, filters ListFilters) ([]LocalWorklog, EffectiveFilters, error) {
	items := make([]LocalWorklog, 0)
	effective, err := s.WalkList(ctx, cfg, filters, func(_ EffectiveFilters, item LocalWorklog) error {
		items = append(items, item)
		return nil
	})
	return items, effective, err
}

// WalkList visits active records in the same order as List without buffering them.
func (s *Service) WalkList(ctx context.Context, cfg config.EffectiveConfig, filters ListFilters, visit func(EffectiveFilters, LocalWorklog) error) (EffectiveFilters, error) {
	if !hasListTimeSelector(filters) && filters.Epic == nil && !filters.Unassigned && filters.Metadata == nil {
		return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "date", Message: "worklogs list requires at least one time selector, --epic, or --unassigned"}}}
	}
	effective, err := normalizeListFiltersAt(cfg, filters, false, s.now)
	if err != nil {
		return EffectiveFilters{}, err
	}
	err = walkActive(ctx, effective, s.store.DB(), func(item LocalWorklog) error {
		return visit(effective, item)
	})
	return effective, err
}

func (s *Service) Search(ctx context.Context, cfg config.EffectiveConfig, input SearchInput) ([]LocalWorklog, EffectiveFilters, string, error) {
	effective, err := normalizeListFiltersAt(cfg, input.ListFilters, false, s.now)
	if err != nil {
		return nil, EffectiveFilters{}, "", err
	}

	query, err := normalizeSearchQuery(input.Query)
	if err != nil {
		return nil, EffectiveFilters{}, "", err
	}

	items, err := s.searchActive(ctx, effective, query)
	return items, effective, query, err
}

func (s *Service) Show(ctx context.Context, id string) (LocalWorklog, error) {
	row := s.store.DB().QueryRowContext(ctx, `SELECT `+activeWorklogColumns+` FROM worklogs WHERE id = ?`, id)
	worklog, err := scanWorklog(row)
	if err == nil {
		return worklog, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return LocalWorklog{}, ErrNotFound
	}
	return LocalWorklog{}, err
}

// ActiveIssueTotalSeconds returns the all-time duration of active local
// worklogs allocated to one exact issue key. Trashed worklogs are excluded.
func (s *Service) ActiveIssueTotalSeconds(ctx context.Context, issueKey string) (int, error) {
	if !issueKeyPattern.MatchString(issueKey) {
		return 0, ValidationError{Issues: []ValidationIssue{{Field: "issue", Message: "must match <PROJECTKEY>-<NUMBER>"}}}
	}

	var total int
	if err := s.store.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(duration_seconds), 0) FROM worklogs WHERE issue_key = ?`, issueKey).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Service) PreviewAdd(ctx context.Context, cfg config.EffectiveConfig, input AddInput) (AddResult, error) {
	result, err := s.prepareAdd(ctx, cfg, input)
	if err != nil {
		return AddResult{}, err
	}
	result.DryRun = true
	return result, nil
}

func (s *Service) Add(ctx context.Context, cfg config.EffectiveConfig, input AddInput) (AddResult, error) {
	var result AddResult
	err := s.store.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
		var err error
		result, err = s.AddInImmediateTransaction(ctx, cfg, input, conn)
		return err
	})
	if err != nil {
		return AddResult{}, err
	}
	return result, nil
}

// AddInImmediateTransaction validates and inserts worklogs on a connection
// whose caller owns an active SQLite immediate transaction.
func (s *Service) AddInImmediateTransaction(ctx context.Context, cfg config.EffectiveConfig, input AddInput, conn *sql.Conn) (AddResult, error) {
	result, err := s.prepareAddWithQueryer(ctx, cfg, input, conn)
	if err != nil {
		return AddResult{}, err
	}
	if input.IfMatch != "" && input.IfMatch != result.ReviewToken {
		return AddResult{}, fmt.Errorf("%w: placement changed; run with --preview again", ErrConflict)
	}
	if len(input.ExpectedPlacement) > 0 && !placementMatches(result.Records, input.ExpectedPlacement) {
		return AddResult{}, ErrPlacementChanged
	}

	now := s.now().UTC()
	created := make([]LocalWorklog, 0, len(result.Records))
	statement, err := conn.PrepareContext(ctx, `INSERT INTO worklogs(id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at, metadata_json) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return AddResult{}, err
	}
	defer statement.Close()
	for _, candidate := range result.Records {
		worklog := LocalWorklog{
			ID:              uuid.NewString(),
			IssueKey:        candidate.IssueKey,
			StartedAtUTC:    candidate.StartedAtUTC,
			DurationSeconds: candidate.DurationSeconds,
			Description:     candidate.Description,
			Metadata:        candidate.Metadata,
			CreatedAt:       now,
			UpdatedAt:       now,
			Revision:        1,
		}

		if _, err := statement.ExecContext(ctx,
			worklog.ID,
			worklog.IssueKey,
			sqlitestore.RFC3339UTC(worklog.StartedAtUTC),
			worklog.DurationSeconds,
			worklog.Description,
			sqlitestore.RFC3339UTC(now),
			sqlitestore.RFC3339UTC(now),
			worklog.Metadata,
		); err != nil {
			return AddResult{}, err
		}
		created = append(created, worklog)
	}
	result.Records = created
	return result, nil
}

func (s *Service) prepareAdd(ctx context.Context, cfg config.EffectiveConfig, input AddInput) (AddResult, error) {
	return s.prepareAddWithQueryer(ctx, cfg, input, s.store.DB())
}

type sqlQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Service) prepareAddWithQueryer(ctx context.Context, cfg config.EffectiveConfig, input AddInput, queryer sqlQueryer) (AddResult, error) {
	if err := validateMetadata(input.Metadata, "metadata"); err != nil {
		return AddResult{}, err
	}
	candidates, err := s.prepareAddCandidates(ctx, cfg, input, queryer)
	if err != nil {
		return AddResult{}, err
	}
	if err := s.validateAddConflictsWithQueryer(ctx, cfg, candidates, input.Force, queryer); err != nil {
		return AddResult{}, err
	}
	for i := range candidates {
		candidates[i].Metadata = input.Metadata
	}
	result := AddResult{Records: candidates}
	if input.Fit || input.Fill {
		result.ReviewToken = reviewToken(candidates, 0)
	}
	return result, nil
}

func (s *Service) prepareAddCandidates(ctx context.Context, cfg config.EffectiveConfig, input AddInput, queryer sqlQueryer) ([]LocalWorklog, error) {
	if input.Overtime && !input.Fit && !input.Fill {
		return nil, ValidationError{Issues: []ValidationIssue{{Field: "placement", Message: "overtime requires fit or fill"}}}
	}
	if placementCount(input) != 1 {
		return nil, ValidationError{Issues: []ValidationIssue{{Field: "placement", Message: "provide exactly one of started, started_utc, fit, or fill"}}}
	}
	if input.Fit || input.Fill {
		return s.prepareAutomaticAddCandidates(ctx, cfg, input, queryer)
	}

	if hasAutomaticPlacementOnlyAddFlags(input) {
		return nil, ValidationError{Issues: []ValidationIssue{{Field: "placement", Message: "date-window and workday flags require fit or fill"}}}
	}

	candidate, err := buildCandidate(cfg, AddCandidateInput{
		IssueKey:    input.IssueKey,
		Started:     input.Started,
		StartedUTC:  input.StartedUTC,
		Duration:    input.Duration,
		Description: input.Description,
	})
	if err != nil {
		return nil, err
	}

	return []LocalWorklog{candidate}, nil
}

func (s *Service) prepareAutomaticAddCandidates(ctx context.Context, cfg config.EffectiveConfig, input AddInput, queryer sqlQueryer) ([]LocalWorklog, error) {
	candidateBase, err := buildAddBaseCandidate(cfg, input.IssueKey, input.Duration, input.Description)
	if err != nil {
		return nil, err
	}

	filters, err := normalizeContextFiltersAt(cfg, ContextInput{
		Today:         input.Today,
		Yesterday:     input.Yesterday,
		Tomorrow:      input.Tomorrow,
		Monday:        input.Monday,
		Tuesday:       input.Tuesday,
		Wednesday:     input.Wednesday,
		Thursday:      input.Thursday,
		Friday:        input.Friday,
		Saturday:      input.Saturday,
		Sunday:        input.Sunday,
		CurrentWeek:   input.CurrentWeek,
		LastWeek:      input.LastWeek,
		CurrentMonth:  input.CurrentMonth,
		LastMonth:     input.LastMonth,
		From:          input.From,
		To:            input.To,
		WeekOffset:    input.WeekOffset,
		WeekOffsetSet: input.WeekOffsetSet,
	}, s.now)
	if err != nil {
		return nil, err
	}
	window, err := normalizeWorkdayWindow(cfg, ContextInput{
		DayStart: input.DayStart,
		DayEnd:   input.DayEnd,
		Lunch:    input.Lunch,
		NoLunch:  input.NoLunch,
	})
	if err != nil {
		return nil, err
	}

	active, err := s.listActiveOverlappingWithQueryer(ctx, filters.From.UTC(), filters.To.UTC().Add(time.Second), queryer)
	if err != nil {
		return nil, err
	}

	selectedDates := selectedContextDates(filters.From, filters.To, cfg.Location)
	plan := buildAutomaticAddPlan(cfg, selectedDates, window, active, candidateBase, input.Fit, input.Overtime)
	if len(plan) > 0 {
		return plan, nil
	}
	if !input.Overtime && len(buildAutomaticAddPlan(cfg, selectedDates, window, active, candidateBase, input.Fit, true)) > 0 {
		return nil, noAutomaticPlacementError(true)
	}
	return nil, noAutomaticPlacementError(false)
}

func (patch PatchInput) changesCanonicalFields() bool {
	return patch.IssueKey != nil || patch.Started != nil || patch.StartedUTC != nil || patch.Duration != nil || patch.Description != nil
}

// PreviewUpdate validates a patch without changing the stored record.
func (s *Service) PreviewUpdate(ctx context.Context, cfg config.EffectiveConfig, id string, patch PatchInput) (LocalWorklog, LocalWorklog, error) {
	current, err := s.Show(ctx, id)
	if err != nil {
		return LocalWorklog{}, LocalWorklog{}, err
	}
	if !patch.changesCanonicalFields() && patch.Metadata == nil {
		return LocalWorklog{}, LocalWorklog{}, ValidationError{Issues: []ValidationIssue{{Field: "worklogs.update", Message: "at least one patch flag is required"}}}
	}
	if patch.Started != nil && patch.StartedUTC != nil {
		return LocalWorklog{}, LocalWorklog{}, ValidationError{Issues: []ValidationIssue{{Field: "started", Message: "cannot be combined with started_utc"}}}
	}
	if patch.ExpectedRevision <= 0 {
		return LocalWorklog{}, LocalWorklog{}, ValidationError{Issues: []ValidationIssue{{Field: "revision", Message: "expected revision is required"}}}
	}
	if current.Revision != patch.ExpectedRevision {
		return LocalWorklog{}, LocalWorklog{}, fmt.Errorf("%w: worklog changed since it was loaded", ErrConflict)
	}

	next := current
	if patch.Metadata != nil {
		if err := validateMetadata(*patch.Metadata, "metadata"); err != nil {
			return LocalWorklog{}, LocalWorklog{}, err
		}
		next.Metadata = *patch.Metadata
	}
	if !patch.changesCanonicalFields() {
		return current, next, nil
	}

	input := AddCandidateInput{
		IssueKey:    current.IssueKey,
		Description: current.Description,
		StartedUTC:  sqlitestore.RFC3339UTC(current.StartedAtUTC),
		Duration:    fmt.Sprintf("%ds", current.DurationSeconds),
	}
	if patch.IssueKey != nil {
		input.IssueKey = *patch.IssueKey
	}
	if patch.Started != nil {
		input.Started = *patch.Started
		input.StartedUTC = ""
	}
	if patch.StartedUTC != nil {
		input.StartedUTC = *patch.StartedUTC
		input.Started = ""
	}
	if patch.Duration != nil {
		input.Duration = *patch.Duration
	}
	if patch.Description != nil {
		input.Description = *patch.Description
	}

	// A key-only edit retains historically valid timing even if the operator
	// has since increased the minimum creation duration.
	retainedConfig := cfg
	retainedConfig.MinimumDurationSeconds = 0
	candidate, err := buildCandidate(retainedConfig, input)
	if err != nil {
		return LocalWorklog{}, LocalWorklog{}, err
	}
	if !candidate.StartedAtUTC.Equal(current.StartedAtUTC) || candidate.DurationSeconds != current.DurationSeconds || candidate.Description != current.Description {
		candidate, err = buildCandidate(cfg, input)
		if err != nil {
			return LocalWorklog{}, LocalWorklog{}, err
		}
	}

	if err := s.validateConflicts(ctx, cfg, candidate, id, patch.Force); err != nil {
		return LocalWorklog{}, LocalWorklog{}, err
	}

	next.IssueKey = candidate.IssueKey
	next.StartedAtUTC = candidate.StartedAtUTC
	next.DurationSeconds = candidate.DurationSeconds
	next.Description = candidate.Description
	return current, next, nil
}

func (s *Service) Update(ctx context.Context, cfg config.EffectiveConfig, id string, patch PatchInput) (LocalWorklog, error) {
	_, next, err := s.PreviewUpdate(ctx, cfg, id, patch)
	if err != nil {
		return LocalWorklog{}, err
	}

	next.UpdatedAt = s.now().UTC()
	next.Revision++
	updatedAt := sqlitestore.RFC3339UTC(next.UpdatedAt)
	var result sql.Result
	if patch.changesCanonicalFields() {
		result, err = s.store.DB().ExecContext(ctx,
			`UPDATE worklogs SET issue_key = ?, started_at_utc = ?, duration_seconds = ?, description = ?, metadata_json = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND revision = ?`,
			next.IssueKey, sqlitestore.RFC3339UTC(next.StartedAtUTC), next.DurationSeconds, next.Description,
			next.Metadata, updatedAt, id, patch.ExpectedRevision,
		)
	} else {
		result, err = s.store.DB().ExecContext(ctx,
			`UPDATE worklogs SET metadata_json = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND revision = ?`,
			next.Metadata, updatedAt, id, patch.ExpectedRevision,
		)
	}
	if err != nil {
		return LocalWorklog{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return LocalWorklog{}, err
	}
	if affected == 0 {
		return LocalWorklog{}, fmt.Errorf("%w: worklog changed since it was loaded", ErrConflict)
	}
	return next, nil
}

func (s *Service) Delete(ctx context.Context, id string, expectedRevision int64) (DeleteResult, error) {
	current, err := s.Show(ctx, id)
	if err != nil {
		return DeleteResult{}, err
	}

	if expectedRevision <= 0 {
		return DeleteResult{}, ValidationError{Issues: []ValidationIssue{{Field: "revision", Message: "expected revision is required"}}}
	}
	deletedAt := s.now().UTC()
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return DeleteResult{}, err
	}

	trashIDs, err := archiveLocalUserDeletedTx(tx, []LocalWorklog{current}, deletedAt)
	if err != nil {
		_ = tx.Rollback()
		return DeleteResult{}, err
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM worklogs WHERE id = ? AND revision = ?`, id, expectedRevision)
	if err != nil {
		_ = tx.Rollback()
		return DeleteResult{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		_ = tx.Rollback()
		return DeleteResult{}, err
	}
	if affected == 0 {
		_ = tx.Rollback()
		return DeleteResult{}, fmt.Errorf("%w: worklog changed since it was loaded", ErrConflict)
	}
	if err := tx.Commit(); err != nil {
		return DeleteResult{}, err
	}

	return DeleteResult{
		ID:        current.ID,
		TrashID:   trashIDs[0],
		IssueKey:  current.IssueKey,
		DeletedAt: deletedAt,
	}, nil
}

func (s *Service) DeleteBatch(ctx context.Context, cfg config.EffectiveConfig, filters DeleteFilters, dryRun bool) (DeleteBatchResult, error) {
	operationNow := s.now().UTC().Truncate(time.Second)
	effective, err := normalizeDeleteFiltersAt(cfg, filters, func() time.Time { return operationNow })
	if err != nil {
		return DeleteBatchResult{}, err
	}
	if !hasEffectiveDeleteSelector(effective) {
		return DeleteBatchResult{}, ValidationError{Issues: []ValidationIssue{{Field: "delete", Message: "batch delete requires at least one selector"}}}
	}

	items, err := s.listActiveForDeleteWithQueryer(ctx, effective, s.store.DB())
	if err != nil {
		return DeleteBatchResult{}, err
	}

	result := DeleteBatchResult{
		Filters: effective,
		Items:   items,
		DryRun:  dryRun,
	}
	if dryRun || len(items) == 0 {
		return result, nil
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return DeleteBatchResult{}, err
	}

	result.Deleted, err = archiveAndDeleteWorklogsTx(ctx, tx, items, operationNow)
	if err != nil {
		_ = tx.Rollback()
		return DeleteBatchResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return DeleteBatchResult{}, err
	}

	return result, nil
}

func (s *Service) DeleteBatchExpected(ctx context.Context, cfg config.EffectiveConfig, filters ListFilters, expected []DeleteExpectation) (DeleteBatchResult, error) {
	effective, err := normalizeListFiltersAt(cfg, filters, false, s.now)
	if err != nil {
		return DeleteBatchResult{}, err
	}
	if effective.IssueKey == nil && effective.From == nil && effective.To == nil {
		return DeleteBatchResult{}, ValidationError{Issues: []ValidationIssue{{Field: "delete", Message: "batch delete requires at least one selector"}}}
	}
	if len(expected) == 0 {
		return DeleteBatchResult{}, ValidationError{Issues: []ValidationIssue{{Field: "expected", Message: "at least one expected worklog is required"}}}
	}
	expectedByID := make(map[string]int64, len(expected))
	for _, item := range expected {
		if item.ID == "" || item.Revision <= 0 {
			return DeleteBatchResult{}, ValidationError{Issues: []ValidationIssue{{Field: "expected", Message: "each expected worklog requires an id and positive revision"}}}
		}
		if _, duplicate := expectedByID[item.ID]; duplicate {
			return DeleteBatchResult{}, ValidationError{Issues: []ValidationIssue{{Field: "expected", Message: "expected worklog ids must be unique"}}}
		}
		expectedByID[item.ID] = item.Revision
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return DeleteBatchResult{}, err
	}
	items, err := s.listActiveWithQueryer(ctx, effective, tx)
	if err != nil {
		_ = tx.Rollback()
		return DeleteBatchResult{}, err
	}
	if !matchesDeleteExpectations(items, expectedByID) {
		_ = tx.Rollback()
		return DeleteBatchResult{}, fmt.Errorf("%w: selected worklogs changed since confirmation", ErrConflict)
	}

	deleted, err := archiveAndDeleteWorklogsTx(ctx, tx, items, s.now().UTC())
	if err != nil {
		_ = tx.Rollback()
		return DeleteBatchResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return DeleteBatchResult{}, err
	}
	return DeleteBatchResult{Filters: EffectiveDeleteFilters{EffectiveFilters: effective}, Items: items, Deleted: deleted}, nil
}

func normalizeDeleteFiltersAt(cfg config.EffectiveConfig, filters DeleteFilters, now func() time.Time) (EffectiveDeleteFilters, error) {
	capturedNow := now().UTC().Truncate(time.Second)
	effective, err := normalizeListFiltersAt(cfg, filters.ListFilters, false, func() time.Time { return capturedNow })
	if err != nil {
		return EffectiveDeleteFilters{}, err
	}
	result := EffectiveDeleteFilters{EffectiveFilters: effective}
	if filters.CreatedWithin == "" {
		return result, nil
	}
	duration, err := time.ParseDuration(filters.CreatedWithin)
	if err != nil {
		return EffectiveDeleteFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "created_within", Message: "must be a valid Go duration"}}}
	}
	if duration <= 0 {
		return EffectiveDeleteFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "created_within", Message: "must be positive"}}}
	}
	if duration%time.Second != 0 {
		return EffectiveDeleteFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "created_within", Message: "must normalize to whole seconds"}}}
	}
	createdFrom := capturedNow.Add(-duration)
	result.CreatedFrom = &createdFrom
	result.CreatedTo = &capturedNow
	return result, nil
}

func hasEffectiveDeleteSelector(filters EffectiveDeleteFilters) bool {
	return filters.IssueKey != nil || filters.IssuePrefix != nil || filters.From != nil || filters.To != nil || filters.CreatedFrom != nil
}

func matchesDeleteExpectations(items []LocalWorklog, expectedByID map[string]int64) bool {
	if len(items) != len(expectedByID) {
		return false
	}
	for _, item := range items {
		revision, ok := expectedByID[item.ID]
		if !ok || revision != item.Revision {
			return false
		}
	}
	return true
}

func archiveAndDeleteWorklogsTx(ctx context.Context, tx *sql.Tx, items []LocalWorklog, deletedAt time.Time) ([]DeleteMapping, error) {
	trashIDs, err := archiveLocalUserDeletedTx(tx, items, deletedAt)
	if err != nil {
		return nil, err
	}
	deleted := make([]DeleteMapping, 0, len(items))
	statement, err := tx.PrepareContext(ctx, `DELETE FROM worklogs WHERE id = ? AND revision = ?`)
	if err != nil {
		return nil, err
	}
	defer statement.Close()
	for _, item := range items {
		result, err := statement.ExecContext(ctx, item.ID, item.Revision)
		if err != nil {
			return nil, err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		if affected == 0 {
			return nil, fmt.Errorf("%w: worklog %s changed since it was selected", ErrConflict, item.ID)
		}
		deleted = append(deleted, DeleteMapping{ID: item.ID, TrashID: trashIDs[len(deleted)]})
	}
	return deleted, nil
}

func archiveLocalUserDeletedTx(tx *sql.Tx, items []LocalWorklog, deletedAt time.Time) ([]string, error) {
	archive := make([]TrashArchiveInput, 0, len(items))
	for index := range items {
		item := &items[index]
		archive = append(archive, TrashArchiveInput{
			StorageScope: TrashScopeLocal, SourceWorklogID: item.ID,
			SourceCreatedAt: &item.CreatedAt, SourceUpdatedAt: &item.UpdatedAt, SourceRevision: &item.Revision,
			IssueKey: item.IssueKey, StartedAtUTC: item.StartedAtUTC, DurationSeconds: item.DurationSeconds,
			Description: item.Description, Metadata: item.Metadata, TrashedAt: deletedAt, ReasonCode: "local_user_deleted",
			ReasonDetail: "deleted by local operator", PlanDirection: "local",
		})
	}
	return InsertTrashRowsTx(tx, archive)
}

type AddCandidateInput struct {
	IssueKey    string
	Started     string
	StartedUTC  string
	Duration    string
	Description string
}

func buildCandidate(cfg config.EffectiveConfig, input AddCandidateInput) (LocalWorklog, error) {
	issues := make([]ValidationIssue, 0)
	if input.IssueKey != "" && !issueKeyPattern.MatchString(input.IssueKey) {
		issues = append(issues, ValidationIssue{Field: "issue", Message: "must match <PROJECTKEY>-<NUMBER>"})
	}

	startedCount := 0
	if input.Started != "" {
		startedCount++
	}
	if input.StartedUTC != "" {
		startedCount++
	}
	if startedCount != 1 {
		issues = append(issues, ValidationIssue{Field: "started", Message: "provide exactly one of started or started_utc"})
	}

	startedAtUTC, startErr := parseStartedAt(cfg, input.Started, input.StartedUTC)
	if startErr != nil {
		issues = append(issues, ValidationIssue{Field: "started", Message: startErr.Error()})
	}

	durationSeconds, durationErr := parseDuration(input.Duration, cfg.MinimumDurationSeconds)
	if durationErr != nil {
		issues = append(issues, ValidationIssue{Field: "duration", Message: durationErr.Error()})
	}

	description, descriptionErr := normalizeDescription(input.Description)
	if descriptionErr != nil {
		issues = append(issues, ValidationIssue{Field: "description", Message: descriptionErr.Error()})
	}

	if len(issues) > 0 {
		return LocalWorklog{}, ValidationError{Issues: issues}
	}

	return LocalWorklog{
		IssueKey:        input.IssueKey,
		StartedAtUTC:    startedAtUTC,
		DurationSeconds: durationSeconds,
		Description:     description,
	}, nil
}

func buildAddBaseCandidate(cfg config.EffectiveConfig, issueKey string, duration string, description string) (LocalWorklog, error) {
	issues := make([]ValidationIssue, 0)
	if issueKey != "" && !issueKeyPattern.MatchString(issueKey) {
		issues = append(issues, ValidationIssue{Field: "issue", Message: "must match <PROJECTKEY>-<NUMBER>"})
	}

	durationSeconds, durationErr := parseDuration(duration, cfg.MinimumDurationSeconds)
	if durationErr != nil {
		issues = append(issues, ValidationIssue{Field: "duration", Message: durationErr.Error()})
	}

	normalizedDescription, descriptionErr := normalizeDescription(description)
	if descriptionErr != nil {
		issues = append(issues, ValidationIssue{Field: "description", Message: descriptionErr.Error()})
	}

	if len(issues) > 0 {
		return LocalWorklog{}, ValidationError{Issues: issues}
	}

	return LocalWorklog{
		IssueKey:        issueKey,
		DurationSeconds: durationSeconds,
		Description:     normalizedDescription,
	}, nil
}

func placementCount(input AddInput) int {
	count := 0
	if input.Started != "" {
		count++
	}
	if input.StartedUTC != "" {
		count++
	}
	if input.Fit {
		count++
	}
	if input.Fill {
		count++
	}
	return count
}

func hasAutomaticPlacementOnlyAddFlags(input AddInput) bool {
	return input.Today ||
		input.Yesterday ||
		input.Tomorrow ||
		input.Monday ||
		input.Tuesday ||
		input.Wednesday ||
		input.Thursday ||
		input.Friday ||
		input.Saturday ||
		input.Sunday ||
		input.CurrentWeek ||
		input.LastWeek ||
		input.CurrentMonth ||
		input.LastMonth ||
		input.From != "" ||
		input.To != "" ||
		input.DayStart != "" ||
		input.DayEnd != "" ||
		input.Lunch != "" ||
		input.NoLunch
}

func (s *Service) validateConflicts(ctx context.Context, cfg config.EffectiveConfig, candidate LocalWorklog, excludeID string, force bool) error {
	return s.validateConflictsWithQueryer(ctx, candidate, excludeID, force, cfg.Location, s.store.DB())
}

func (s *Service) validateConflictsWithQueryer(ctx context.Context, candidate LocalWorklog, excludeID string, force bool, location *time.Location, queryer sqlQueryer) error {
	if force {
		return nil
	}

	existing, err := s.listActiveOverlappingWithQueryer(ctx, candidate.StartedAtUTC, worklogEnd(candidate), queryer)
	if err != nil {
		return err
	}

	conflictingIDs := make([]string, 0)
	conflictingWindows := make([][2]string, 0)
	reason := ""
	for _, item := range existing {
		if item.ID == excludeID {
			continue
		}
		if isDuplicate(candidate, item) {
			reason = "duplicate"
			conflictingIDs = append(conflictingIDs, item.ID)
			continue
		}
		if overlaps(candidate, item) {
			if reason == "" {
				reason = "overlap"
			}
			conflictingIDs = append(conflictingIDs, item.ID)
			conflictingWindows = append(conflictingWindows, [2]string{
				sqlitestore.RFC3339UTC(item.StartedAtUTC),
				sqlitestore.RFC3339UTC(item.StartedAtUTC.Add(time.Duration(item.DurationSeconds) * time.Second)),
			})
		}
	}

	if len(conflictingIDs) == 0 {
		return nil
	}

	return ValidationError{
		Conflict: &ConflictDetail{
			Reason:             reason,
			Attempted:          ToRecordView(candidate, location),
			ConflictingIDs:     conflictingIDs,
			ConflictingWindows: conflictingWindows,
		},
	}
}

func (s *Service) validateAddConflicts(ctx context.Context, cfg config.EffectiveConfig, candidates []LocalWorklog, force bool) error {
	return s.validateAddConflictsWithQueryer(ctx, cfg, candidates, force, s.store.DB())
}

func (s *Service) validateAddConflictsWithQueryer(ctx context.Context, cfg config.EffectiveConfig, candidates []LocalWorklog, force bool, queryer sqlQueryer) error {
	if force || len(candidates) == 0 {
		return nil
	}

	windowStart, windowEnd := worklogEnvelope(candidates)
	existing, err := s.listActiveOverlappingWithQueryer(ctx, windowStart, windowEnd, queryer)
	if err != nil {
		return err
	}

	checkSet := make([]LocalWorklog, 0, len(existing)+len(candidates))
	checkSet = append(checkSet, existing...)
	for index, candidate := range candidates {
		conflictingIDs := make([]string, 0)
		conflictingWindows := make([][2]string, 0)
		reason := ""
		for _, item := range checkSet {
			if isDuplicate(candidate, item) {
				reason = "duplicate"
				conflictingIDs = append(conflictingIDs, item.ID)
				continue
			}
			if overlaps(candidate, item) {
				if reason == "" {
					reason = "overlap"
				}
				conflictingIDs = append(conflictingIDs, item.ID)
				conflictingWindows = append(conflictingWindows, [2]string{
					sqlitestore.RFC3339UTC(item.StartedAtUTC),
					sqlitestore.RFC3339UTC(item.StartedAtUTC.Add(time.Duration(item.DurationSeconds) * time.Second)),
				})
			}
		}
		if len(conflictingIDs) > 0 {
			return ValidationError{
				Conflict: &ConflictDetail{
					Reason:             reason,
					Attempted:          ToRecordView(candidate, cfg.Location),
					ConflictingIDs:     conflictingIDs,
					ConflictingWindows: conflictingWindows,
				},
			}
		}
		checkSet = append(checkSet, candidates[index])
	}

	return nil
}

func (s *Service) listActive(ctx context.Context, filters EffectiveFilters) ([]LocalWorklog, error) {
	return s.listActiveWithQueryer(ctx, filters, s.store.DB())
}

func (s *Service) listActiveWithQueryer(ctx context.Context, filters EffectiveFilters, queryer sqlQueryer) ([]LocalWorklog, error) {
	items := make([]LocalWorklog, 0)
	err := walkActive(ctx, filters, queryer, func(item LocalWorklog) error {
		items = append(items, item)
		return nil
	})
	return items, err
}

func walkActive(ctx context.Context, filters EffectiveFilters, queryer sqlQueryer, visit func(LocalWorklog) error) error {
	query := `SELECT ` + activeWorklogColumns + ` FROM worklogs`
	args := make([]any, 0)
	where := buildWhereClause(filters, false, &args)
	if filters.Metadata != nil {
		if where == "" {
			where = " WHERE metadata_json IS NOT NULL"
		} else {
			where += " AND metadata_json IS NOT NULL"
		}
	}
	query += where + ` ORDER BY started_at_utc ASC, id ASC`

	rows, err := queryer.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		item, err := scanWorklog(rows)
		if err != nil {
			return err
		}
		if filters.Metadata == nil || filters.Metadata.matches(item.Metadata) {
			if err := visit(item); err != nil {
				return err
			}
		}
	}

	return rows.Err()
}

func (s *Service) listActiveForDeleteWithQueryer(ctx context.Context, filters EffectiveDeleteFilters, queryer sqlQueryer) ([]LocalWorklog, error) {
	query := `SELECT ` + activeWorklogColumns + ` FROM worklogs`
	args := make([]any, 0)
	where := buildWhereClause(filters.EffectiveFilters, false, &args)
	conditions := make([]string, 0, 2)
	if filters.CreatedFrom != nil {
		conditions = append(conditions, "created_at >= ?")
		args = append(args, sqlitestore.RFC3339UTC(filters.CreatedFrom.UTC()))
	}
	if filters.CreatedTo != nil {
		conditions = append(conditions, "created_at <= ?")
		args = append(args, sqlitestore.RFC3339UTC(filters.CreatedTo.UTC()))
	}
	if len(conditions) > 0 {
		if where == "" {
			where = " WHERE " + strings.Join(conditions, " AND ")
		} else {
			where += " AND " + strings.Join(conditions, " AND ")
		}
	}
	query += where + ` ORDER BY started_at_utc ASC, id ASC`

	rows, err := queryer.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]LocalWorklog, 0)
	for rows.Next() {
		item, err := scanWorklog(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) listActiveOverlappingWithQueryer(ctx context.Context, windowStart, windowEnd time.Time, queryer sqlQueryer) ([]LocalWorklog, error) {
	rows, err := queryer.QueryContext(ctx, `
		SELECT `+activeWorklogColumns+`
		FROM worklogs
		WHERE started_at_utc < ?
		  AND unixepoch(started_at_utc) + duration_seconds > unixepoch(?)
		ORDER BY started_at_utc ASC, id ASC`,
		sqlitestore.RFC3339UTC(windowEnd.UTC()),
		sqlitestore.RFC3339UTC(windowStart.UTC()),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]LocalWorklog, 0)
	for rows.Next() {
		item, err := scanWorklog(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) searchActive(ctx context.Context, filters EffectiveFilters, query string) ([]LocalWorklog, error) {
	args := make([]any, 0)
	where := buildWhereClause(filters, false, &args)
	if where == "" {
		where = " WHERE "
	} else {
		where += " AND "
	}
	args = append(args, literalSubstringPattern(query))
	statement := `SELECT ` + activeWorklogColumns + ` FROM worklogs` + where + `description LIKE ? ESCAPE '\' COLLATE NOCASE ORDER BY started_at_utc DESC, id ASC`

	rows, err := s.store.DB().QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]LocalWorklog, 0)
	for rows.Next() {
		item, err := scanWorklog(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}

	return items, rows.Err()
}

func normalizeListFilters(cfg config.EffectiveConfig, filters ListFilters, allowDeleted bool) (EffectiveFilters, error) {
	return normalizeListFiltersAt(cfg, filters, allowDeleted, time.Now)
}

func normalizeListFiltersAt(cfg config.EffectiveConfig, filters ListFilters, allowDeleted bool, now func() time.Time) (EffectiveFilters, error) {
	if filters.Unassigned && (filters.Issue != "" || filters.IssuePrefix != "" || filters.Epic != nil) {
		return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "unassigned", Message: "cannot be combined with issue, issue-prefix, or epic"}}}
	}
	from, to, err := ResolveDateWindowSelectionAt(cfg, DateWindowSelection{
		Today:         filters.Today,
		Yesterday:     filters.Yesterday,
		Tomorrow:      filters.Tomorrow,
		Monday:        filters.Monday,
		Tuesday:       filters.Tuesday,
		Wednesday:     filters.Wednesday,
		Thursday:      filters.Thursday,
		Friday:        filters.Friday,
		Saturday:      filters.Saturday,
		Sunday:        filters.Sunday,
		CurrentWeek:   filters.CurrentWeek,
		LastWeek:      filters.LastWeek,
		CurrentMonth:  filters.CurrentMonth,
		LastMonth:     filters.LastMonth,
		From:          filters.From,
		To:            filters.To,
		WeekOffset:    filters.WeekOffset,
		WeekOffsetSet: filters.WeekOffsetSet,
	}, now)
	if err != nil {
		return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "date", Message: err.Error()}}}
	}

	fields, err := normalizeFields(filters.Fields, allowDeleted)
	if err != nil {
		return EffectiveFilters{}, err
	}

	effective := EffectiveFilters{
		Fields:     fields,
		Unassigned: filters.Unassigned,
		Metadata:   filters.Metadata,
	}

	if cfg.LocalTimezoneConfig != nil {
		effective.Timezone = *cfg.LocalTimezoneConfig
	} else {
		effective.Timezone = cfg.Location.String()
	}

	if filters.Issue != "" {
		if !issueKeyPattern.MatchString(filters.Issue) {
			return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "issue", Message: "must match <PROJECTKEY>-<NUMBER>"}}}
		}
		issue := filters.Issue
		effective.IssueKey = &issue
	}
	if filters.IssuePrefix != "" {
		if !issuePrefixPattern.MatchString(filters.IssuePrefix) {
			return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "issue_prefix", Message: "must match <PROJECTKEY>"}}}
		}
		issuePrefix := filters.IssuePrefix
		effective.IssuePrefix = &issuePrefix
	}
	if filters.Epic != nil {
		epic := strings.TrimSpace(*filters.Epic)
		if epic == "" || strings.ContainsFunc(*filters.Epic, unicode.IsControl) || strings.ContainsAny(*filters.Epic, "\u2028\u2029") {
			return EffectiveFilters{}, ValidationError{Issues: []ValidationIssue{{Field: "epic", Message: "must be non-empty single-line text"}}}
		}
		effective.Epic = &epic
	}

	effective.From = from
	effective.To = to

	return effective, nil
}

func hasListTimeSelector(filters ListFilters) bool {
	return HasDateWindowSelection(DateWindowSelection{
		Today:        filters.Today,
		Yesterday:    filters.Yesterday,
		Tomorrow:     filters.Tomorrow,
		Monday:       filters.Monday,
		Tuesday:      filters.Tuesday,
		Wednesday:    filters.Wednesday,
		Thursday:     filters.Thursday,
		Friday:       filters.Friday,
		Saturday:     filters.Saturday,
		Sunday:       filters.Sunday,
		CurrentWeek:  filters.CurrentWeek,
		LastWeek:     filters.LastWeek,
		CurrentMonth: filters.CurrentMonth,
		LastMonth:    filters.LastMonth,
		From:         filters.From,
		To:           filters.To,
	})
}

func normalizeSearchQuery(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", ValidationError{Issues: []ValidationIssue{{Field: "query", Message: "query is required"}}}
	}
	return trimmed, nil
}

func literalSubstringPattern(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(value) + "%"
}

func normalizeFields(fields []string, allowDeleted bool) ([]string, error) {
	if len(fields) == 0 {
		return nil, nil
	}

	allowed := []string{"id", "issue_key", "started_at", "started_at_utc", "duration_seconds", "description", "metadata"}
	if allowDeleted {
		allowed = []string{"id", "issue_key", "deleted_at"}
	}

	seen := map[string]struct{}{}
	normalized := make([]string, 0, len(fields))
	for _, field := range fields {
		if _, ok := seen[field]; ok {
			return nil, ValidationError{Issues: []ValidationIssue{{Field: "fields", Message: "contains duplicate field names"}}}
		}
		if !slices.Contains(allowed, field) {
			return nil, ValidationError{Issues: []ValidationIssue{{Field: "fields", Message: fmt.Sprintf("field %q is not valid for this record type", field)}}}
		}
		seen[field] = struct{}{}
		normalized = append(normalized, field)
	}

	return normalized, nil
}

func parseStartedAt(cfg config.EffectiveConfig, localValue, utcValue string) (time.Time, error) {
	switch {
	case localValue != "":
		parsed, err := parseLocalTimestamp(localValue, cfg.Location)
		return parsed.UTC().Round(time.Minute), err
	case utcValue != "":
		parsed, err := time.Parse(time.RFC3339, utcValue)
		if err != nil || parsed.Location() != time.UTC {
			return time.Time{}, errors.New(startedUTCFormatMessage)
		}
		return parsed.UTC().Round(time.Minute), nil
	default:
		return time.Time{}, errors.New("started time is required")
	}
}

func parseLocalTimestamp(value string, location *time.Location) (time.Time, error) {
	return parseLocalTimestampAt(value, location, time.Now)
}

func parseLocalTimestampAt(value string, location *time.Location, now func() time.Time) (time.Time, error) {
	parts := strings.Split(value, "T")
	if len(parts) != 2 {
		return time.Time{}, errors.New(localTimestampFormatMessage)
	}

	dateValue, err := parseDateSelectorAt(parts[0], location, now)
	if err != nil {
		return time.Time{}, err
	}

	clockParts := strings.Split(parts[1], ":")
	if len(clockParts) != 2 {
		return time.Time{}, errors.New(localTimestampFormatMessage)
	}

	hour, minute := 0, 0
	if _, err := fmt.Sscanf(parts[1], "%02d:%02d", &hour, &minute); err != nil {
		return time.Time{}, errors.New(localTimestampFormatMessage)
	}

	candidates := matchingLocalCandidates(dateValue.Year(), dateValue.Month(), dateValue.Day(), hour, minute, location)
	switch len(candidates) {
	case 0:
		return time.Time{}, errors.New("local time does not exist in the effective timezone")
	case 1:
		return candidates[0].UTC(), nil
	default:
		return time.Time{}, errors.New("local time is ambiguous in the effective timezone")
	}
}

func matchingLocalCandidates(year int, month time.Month, day, hour, minute int, location *time.Location) []time.Time {
	guess := time.Date(year, month, day, hour, minute, 0, 0, location)
	start := guess.UTC().Add(-4 * time.Hour)
	end := guess.UTC().Add(4 * time.Hour)

	candidates := make([]time.Time, 0, 2)
	for cursor := start; !cursor.After(end); cursor = cursor.Add(time.Minute) {
		local := cursor.In(location)
		if local.Year() == year && local.Month() == month && local.Day() == day && local.Hour() == hour && local.Minute() == minute {
			candidates = append(candidates, cursor)
		}
	}

	return candidates
}

func parseDateSelectorAt(value string, location *time.Location, now func() time.Time) (time.Time, error) {
	switch value {
	case "today":
		return now().In(location), nil
	case "yesterday":
		return now().In(location).AddDate(0, 0, -1), nil
	case "tomorrow":
		return now().In(location).AddDate(0, 0, 1), nil
	}
	if weekday, ok := semanticWeekday(value); ok {
		start, _ := weekdayBounds(now().In(location), weekday, location)
		return start, nil
	}

	if strings.HasSuffix(value, "d") && (strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-")) {
		offset, err := strconv.Atoi(strings.TrimSuffix(value, "d"))
		if err != nil {
			return time.Time{}, errors.New(dateSelectorFormatMessage)
		}
		return now().In(location).AddDate(0, 0, offset), nil
	}

	parsed, err := time.ParseInLocation("2006-01-02", value, location)
	if err != nil {
		return time.Time{}, errors.New(dateSelectorFormatMessage)
	}

	return parsed, nil
}

func semanticWeekday(value string) (time.Weekday, bool) {
	switch value {
	case "mon":
		return time.Monday, true
	case "tue":
		return time.Tuesday, true
	case "wed":
		return time.Wednesday, true
	case "thu":
		return time.Thursday, true
	case "fri":
		return time.Friday, true
	case "sat":
		return time.Saturday, true
	case "sun":
		return time.Sunday, true
	default:
		return 0, false
	}
}

func dayBounds(date time.Time, location *time.Location) (time.Time, time.Time) {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, location)
	end := time.Date(date.Year(), date.Month(), date.Day(), 23, 59, 59, 0, location)
	return start, end
}

func weekdayBounds(date time.Time, weekday time.Weekday, location *time.Location) (time.Time, time.Time) {
	weekStart, _ := weekBounds(date, location)
	target := weekStart.AddDate(0, 0, weekdayOffsetFromMonday(weekday))
	return dayBounds(target, location)
}

func weekdayOffsetFromMonday(weekday time.Weekday) int {
	if weekday == time.Sunday {
		return 6
	}
	return int(weekday) - 1
}

func weekBounds(date time.Time, location *time.Location) (time.Time, time.Time) {
	local := date.In(location)
	daysSinceMonday := (int(local.Weekday()) + 6) % 7
	weekStartDate := local.AddDate(0, 0, -daysSinceMonday)
	start, _ := dayBounds(weekStartDate, location)
	_, end := dayBounds(weekStartDate.AddDate(0, 0, 6), location)
	return start, end
}

func monthBounds(date time.Time, location *time.Location) (time.Time, time.Time) {
	local := date.In(location)
	start := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, location)
	nextMonth := start.AddDate(0, 1, 0)
	end := nextMonth.Add(-time.Second)
	return start, end
}

func parseDuration(value string, minimumSeconds int) (int, error) {
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, errors.New("duration must be a valid Go duration")
	}
	seconds, err := normalizeDuration(duration)
	if err != nil {
		return 0, err
	}
	if seconds < minimumSeconds {
		return 0, fmt.Errorf("duration must be at least %d seconds", minimumSeconds)
	}
	return seconds, nil
}

func normalizeDescription(value string) (string, error) {
	normalized := strings.Join(strings.Fields(value), " ")
	if normalized == "" {
		return "", errors.New("description must be non-empty")
	}
	return normalized, nil
}

func buildAutomaticAddPlan(cfg config.EffectiveConfig, selectedDates []time.Time, window workdayWindow, active []LocalWorklog, base LocalWorklog, fit bool, overtime bool) []LocalWorklog {
	if fit {
		for _, selectedDate := range selectedDates {
			if plan := buildFitPlanForDate(cfg, selectedDate, window, active, base, overtime); len(plan) > 0 {
				return plan
			}
		}
		return nil
	}
	return buildFillPlanAcrossDates(cfg, selectedDates, window, active, base, overtime)
}

func buildFitPlanForDate(cfg config.EffectiveConfig, selectedDate time.Time, window workdayWindow, active []LocalWorklog, base LocalWorklog, overtime bool) []LocalWorklog {
	freeSlots := buildAddPlacementFreeSlots(cfg, selectedDate, window, active, overtime)
	for _, slot := range freeSlots {
		if slot.DurationSeconds < base.DurationSeconds {
			continue
		}
		return []LocalWorklog{{
			IssueKey:        base.IssueKey,
			StartedAtUTC:    slot.Start.UTC(),
			DurationSeconds: base.DurationSeconds,
			Description:     base.Description,
		}}
	}
	return nil
}

func buildFillPlanAcrossDates(cfg config.EffectiveConfig, selectedDates []time.Time, window workdayWindow, active []LocalWorklog, base LocalWorklog, overtime bool) []LocalWorklog {
	minimumDuration := minuteMinimum(cfg.MinimumDurationSeconds)
	slots := make([]ContextFreeSlot, 0)
	for _, selectedDate := range selectedDates {
		slots = append(slots, buildAddPlacementFreeSlots(cfg, selectedDate, window, active, overtime)...)
	}
	if totalSlotDuration(slots) < base.DurationSeconds {
		return nil
	}

	plan := make([]LocalWorklog, 0)
	remaining := base.DurationSeconds
	for index, slot := range slots {
		if remaining == 0 {
			break
		}
		if slot.DurationSeconds < minimumDuration {
			continue
		}

		duration := min(remaining, slot.DurationSeconds)
		if duration < minimumDuration {
			if len(plan) == 0 {
				return nil
			}
			previous := &plan[len(plan)-1]
			needed := minimumDuration - duration
			if previous.DurationSeconds-needed < minimumDuration {
				return nil
			}
			previous.DurationSeconds -= needed
			duration += needed
			remaining += needed
		}

		availableAfter := totalSlotDuration(slots[index+1:])
		if remaining-duration > availableAfter {
			duration = remaining - availableAfter
			if duration > slot.DurationSeconds || duration < minimumDuration {
				return nil
			}
		}

		plan = append(plan, LocalWorklog{
			IssueKey:        base.IssueKey,
			StartedAtUTC:    slot.Start.UTC(),
			DurationSeconds: duration,
			Description:     base.Description,
		})
		remaining -= duration
	}
	if remaining != 0 {
		return nil
	}
	return plan
}

func totalSlotDuration(slots []ContextFreeSlot) int {
	total := 0
	for _, slot := range slots {
		total += slot.DurationSeconds
	}
	return total
}

func placementMatches(records []LocalWorklog, expected []PlacementExpectation) bool {
	if len(records) != len(expected) {
		return false
	}
	for index, record := range records {
		if !record.StartedAtUTC.Equal(expected[index].StartedAtUTC) || record.DurationSeconds != expected[index].DurationSeconds {
			return false
		}
	}
	return true
}

func buildAddPlacementFreeSlots(cfg config.EffectiveConfig, selectedDate time.Time, window workdayWindow, active []LocalWorklog, overtime bool) []ContextFreeSlot {
	dayStart := time.Date(selectedDate.Year(), selectedDate.Month(), selectedDate.Day(), 0, 0, 0, 0, cfg.Location)
	dayEnd := dayStart.AddDate(0, 0, 1)
	workdayEnd := applyClock(selectedDate, cfg.Location, window.dayEndMinutes)

	occupied := make([]localInterval, 0)
	for _, item := range active {
		startUTC := item.StartedAtUTC
		endUTC := item.StartedAtUTC.Add(time.Duration(item.DurationSeconds) * time.Second)
		startLocal := maxTime(startUTC.In(cfg.Location), dayStart)
		endLocal := minTime(endUTC.In(cfg.Location), dayEnd)
		if !startLocal.Before(endLocal) {
			continue
		}
		occupied = append(occupied, localInterval{
			Start: startLocal,
			End:   endLocal,
			ID:    item.ID,
		})
	}

	base := []localInterval{{
		Start: applyClock(selectedDate, cfg.Location, window.dayStartMinutes),
		End:   dayEnd,
	}}
	if window.lunchStart != nil && window.lunchEnd != nil {
		base = subtractIntervalSet(base, localInterval{
			Start: applyClock(selectedDate, cfg.Location, *window.lunchStart),
			End:   applyClock(selectedDate, cfg.Location, *window.lunchEnd),
		})
	}
	for _, item := range mergeIntervals(sortIntervals(occupied)) {
		base = subtractIntervalSet(base, item)
	}

	slots := make([]ContextFreeSlot, 0, len(base))
	for _, item := range base {
		slot, ok := minuteSlot(item.Start, item.End)
		if !ok {
			continue
		}
		if !overtime && !slot.Start.Before(workdayEnd) {
			continue
		}
		slots = append(slots, slot)
	}
	return slots
}

func noAutomaticPlacementError(overtimeWouldSucceed bool) error {
	message := "no free slot available in the current time window"
	if overtimeWouldSucceed {
		message += "; use --overtime to allow placement starting at or after day_end"
	}
	return ValidationError{Issues: []ValidationIssue{{Field: "placement", Message: message}}}
}

func isDuplicate(a, b LocalWorklog) bool {
	return a.IssueKey == b.IssueKey &&
		a.StartedAtUTC.Equal(b.StartedAtUTC) &&
		a.DurationSeconds == b.DurationSeconds &&
		a.Description == b.Description
}

func overlaps(a, b LocalWorklog) bool {
	aEnd := worklogEnd(a)
	bEnd := worklogEnd(b)
	return a.StartedAtUTC.Before(bEnd) && b.StartedAtUTC.Before(aEnd)
}

func worklogEnd(item LocalWorklog) time.Time {
	return item.StartedAtUTC.Add(time.Duration(item.DurationSeconds) * time.Second)
}

func worklogEnvelope(items []LocalWorklog) (time.Time, time.Time) {
	start := items[0].StartedAtUTC
	end := worklogEnd(items[0])
	for _, item := range items[1:] {
		if item.StartedAtUTC.Before(start) {
			start = item.StartedAtUTC
		}
		if itemEnd := worklogEnd(item); itemEnd.After(end) {
			end = itemEnd
		}
	}
	return start, end
}

const activeWorklogColumns = `id, issue_key, started_at_utc, duration_seconds, description, created_at, updated_at, revision, metadata_json`

func scanWorklog(scanner interface{ Scan(dest ...any) error }) (LocalWorklog, error) {
	var worklog LocalWorklog
	var startedAt string
	var createdAt string
	var updatedAt string
	if err := scanner.Scan(&worklog.ID, &worklog.IssueKey, &startedAt, &worklog.DurationSeconds, &worklog.Description, &createdAt, &updatedAt, &worklog.Revision, &worklog.Metadata); err != nil {
		return LocalWorklog{}, err
	}

	parsed, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return LocalWorklog{}, err
	}
	worklog.StartedAtUTC = parsed.UTC()
	if worklog.CreatedAt, err = time.Parse(time.RFC3339, createdAt); err != nil {
		return LocalWorklog{}, err
	}
	worklog.CreatedAt = worklog.CreatedAt.UTC()
	if worklog.UpdatedAt, err = time.Parse(time.RFC3339, updatedAt); err != nil {
		return LocalWorklog{}, err
	}
	worklog.UpdatedAt = worklog.UpdatedAt.UTC()

	return worklog, nil
}

func buildWhereClause(filters EffectiveFilters, deleted bool, args *[]any) string {
	whereParts := make([]string, 0)
	if filters.Unassigned {
		whereParts = append(whereParts, "issue_key = ''")
	}
	if filters.IssueKey != nil {
		whereParts = append(whereParts, "issue_key = ?")
		*args = append(*args, *filters.IssueKey)
	}
	if filters.IssuePrefix != nil {
		lower, upper := sqlitestore.PrefixRange(*filters.IssuePrefix + "-")
		whereParts = append(whereParts, "issue_key >= ?", "issue_key < ?")
		*args = append(*args, lower, upper)
	}
	if filters.Epic != nil {
		whereParts = append(whereParts, "issue_key IN (SELECT issue_key FROM issues WHERE epic = ?)")
		*args = append(*args, *filters.Epic)
	}

	column := "started_at_utc"
	if deleted {
		column = "started_at_utc"
	}
	if filters.From != nil {
		whereParts = append(whereParts, column+" >= ?")
		*args = append(*args, sqlitestore.RFC3339UTC(filters.From.UTC()))
	}
	if filters.To != nil {
		whereParts = append(whereParts, column+" <= ?")
		*args = append(*args, sqlitestore.RFC3339UTC(filters.To.UTC()))
	}

	if len(whereParts) == 0 {
		return ""
	}

	return " WHERE " + strings.Join(whereParts, " AND ")
}

func ToRecordView(item LocalWorklog, location *time.Location) RecordView {
	return RecordView{
		ID:              item.ID,
		IssueKey:        item.IssueKey,
		StartedAt:       item.StartedAtUTC.In(location).Format(time.RFC3339),
		StartedAtUTC:    sqlitestore.RFC3339UTC(item.StartedAtUTC),
		DurationSeconds: item.DurationSeconds,
		Description:     item.Description,
	}
}
