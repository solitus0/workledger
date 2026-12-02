package sqlite

import (
	"context"
	"database/sql"
)

type DayScheduleOverride struct {
	Date         string
	Revision     string
	DayStart     *string
	DayEnd       *string
	Lunch        *string
	QuotaSeconds *int
}

type dayScheduleReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func ReadDayScheduleOverrides(ctx context.Context, reader dayScheduleReader, from, to string) (map[string]DayScheduleOverride, error) {
	rows, err := reader.QueryContext(ctx, `SELECT date, revision, day_start, day_end, lunch, quota_seconds
		FROM day_schedule_overrides WHERE date BETWEEN ? AND ?`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := make(map[string]DayScheduleOverride)
	for rows.Next() {
		var day DayScheduleOverride
		if err := rows.Scan(&day.Date, &day.Revision, &day.DayStart, &day.DayEnd, &day.Lunch, &day.QuotaSeconds); err != nil {
			return nil, err
		}
		days[day.Date] = day
	}
	return days, rows.Err()
}

func WriteDayScheduleOverride(ctx context.Context, conn *sql.Conn, day DayScheduleOverride) error {
	if day.Revision == "" {
		_, err := conn.ExecContext(ctx, `DELETE FROM day_schedule_overrides WHERE date = ?`, day.Date)
		return err
	}
	_, err := conn.ExecContext(ctx, `INSERT INTO day_schedule_overrides(date, revision, day_start, day_end, lunch, quota_seconds)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(date) DO UPDATE SET revision = excluded.revision,
		day_start = excluded.day_start, day_end = excluded.day_end, lunch = excluded.lunch, quota_seconds = excluded.quota_seconds`,
		day.Date, day.Revision, day.DayStart, day.DayEnd, day.Lunch, day.QuotaSeconds)
	return err
}
