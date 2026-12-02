package worklogs

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/solitus0/workledger/internal/config"
	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

// MovePreview contains same-day destinations with all other bookings fixed.
type MovePreview struct {
	Source    LocalWorklog
	Positions []time.Time
	Day       PlacementDay
}

// PreviewMove accepts revision zero only for an explicit refresh of the source.
func (s *Service) PreviewMove(ctx context.Context, cfg config.EffectiveConfig, id string, revision int64) (MovePreview, error) {
	snapshot, err := s.store.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return MovePreview{}, err
	}
	defer snapshot.Rollback()
	return s.previewMove(ctx, cfg, id, revision, snapshot)
}

func (s *Service) previewMove(ctx context.Context, cfg config.EffectiveConfig, id string, revision int64, queryer worklogQueryer) (MovePreview, error) {
	source, err := showWorklog(ctx, queryer, id)
	if err != nil {
		return MovePreview{}, err
	}
	if revision > 0 && source.Revision != revision {
		return MovePreview{}, ErrConflict
	}
	base, err := buildAddBaseCandidate(cfg, source.IssueKey, fmt.Sprintf("%ds", source.DurationSeconds), source.Description)
	if err != nil {
		return MovePreview{}, err
	}
	if base.DurationSeconds != source.DurationSeconds {
		return MovePreview{}, ValidationError{Issues: []ValidationIssue{{Field: "duration", Message: "edit the worklog duration to whole minutes before moving"}}}
	}
	date := CivilDate(source.StartedAtUTC.In(cfg.Location))
	schedule, err := loadScheduledRange(ctx, queryer, cfg, date, date, scheduleFlags{}, false)
	if err != nil {
		return MovePreview{}, err
	}
	scheduled := schedule.days[0]
	day := scheduled.LocalDate
	hours := scheduled.Hours
	spans := LocalDateSpans(date, date, cfg.Location)
	active, err := listActiveOverlappingSpans(ctx, spans, queryer)
	if err != nil {
		return MovePreview{}, err
	}
	duration := time.Duration(source.DurationSeconds) * time.Second
	anchors := []time.Time{hours.Start, hours.End.Add(-duration)}
	active = slices.DeleteFunc(active, func(item LocalWorklog) bool { return item.ID == id })
	analysis := AnalyzeDayIntervals(day, active)
	result := MovePreview{Source: source, Day: PlacementDay{
		ResolvedDaySchedule: scheduled,
		Bookings:            analysis.overlappingWorklogs(active),
		BookedSeconds:       analysis.BookedSeconds(),
	}}
	for _, item := range result.Day.Bookings {
		anchors = append(anchors, item.StartedAtUTC.Add(-duration), worklogEnd(item))
	}
	slots := analysis.freeSlotsUntil(hours, hours.End)
	for _, anchor := range anchors {
		start := anchor.UTC()
		if !start.Equal(start.Round(time.Minute)) {
			continue
		}
		local := start.In(cfg.Location)
		if local.Format("2006-01-02") != day.Format("2006-01-02") {
			continue
		}
		// Do not present ambiguous or nonexistent local wall-clock destinations.
		parsed, err := parseLocalTimestamp(local.Format("2006-01-02T15:04"), cfg.Location)
		if err != nil || !parsed.Equal(start) {
			continue
		}
		end := start.Add(duration)
		for _, slot := range slots {
			if !start.Before(slot.Start) && !end.After(slot.End) {
				result.Positions = append(result.Positions, start)
				break
			}
		}
	}
	slices.SortFunc(result.Positions, func(a, b time.Time) int { return a.Compare(b) })
	result.Positions = dedupeTimes(result.Positions)
	return result, nil
}

// Move rechecks the displayed destination inside the same transaction as its update.
func (s *Service) Move(ctx context.Context, cfg config.EffectiveConfig, id string, revision int64, destination time.Time) (LocalWorklog, error) {
	if revision <= 0 {
		return LocalWorklog{}, ErrConflict
	}
	var source LocalWorklog
	err := s.store.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
		preview, err := s.previewMove(ctx, cfg, id, revision, conn)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(preview.Positions, func(position time.Time) bool { return position.Equal(destination) }) {
			return ErrPlacementChanged
		}
		source = preview.Source
		if source.StartedAtUTC.Equal(destination) {
			return nil
		}
		source.StartedAtUTC = destination.UTC()
		source.UpdatedAt = s.now().UTC()
		result, err := conn.ExecContext(ctx, `UPDATE worklogs SET started_at_utc = ?, updated_at = ?, revision = revision + 1 WHERE id = ? AND revision = ?`, sqlitestore.RFC3339UTC(source.StartedAtUTC), sqlitestore.RFC3339UTC(source.UpdatedAt), id, revision)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrConflict
		}
		source.Revision++
		return nil
	})
	if err != nil {
		return LocalWorklog{}, err
	}
	return source, nil
}
