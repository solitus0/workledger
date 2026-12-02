package sqlite

import (
	"context"
	"database/sql"
)

// WithImmediateTransaction reserves the writer before run reads or writes.
func (s *Store) WithImmediateTransaction(ctx context.Context, run func(*sql.Conn) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()
	s.trackerMu.Lock()
	tracker := s.externalTracker
	s.trackerMu.Unlock()
	var span revisionSpan
	if tracker != nil {
		if err := conn.QueryRowContext(ctx, domainRevisionQuery).Scan(&span.before); err != nil {
			return err
		}
	}
	if err := run(conn); err != nil {
		return err
	}
	if tracker != nil {
		if err := conn.QueryRowContext(ctx, domainRevisionQuery).Scan(&span.after); err != nil {
			return err
		}
		// Sharing the poll lock makes committing and attributing the new
		// revisions one operation from the tracker's point of view.
		tracker.mu.Lock()
		defer tracker.mu.Unlock()
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return err
	}
	committed = true
	if tracker != nil && !tracker.closed && span.before < span.after {
		if previous := len(tracker.local) - 1; previous >= 0 && tracker.local[previous].after == span.before {
			tracker.local[previous].after = span.after
		} else {
			tracker.local = append(tracker.local, span)
		}
	}
	return nil
}

// ExecDomainWrite applies a single domain statement in the writer transaction.
func (s *Store) ExecDomainWrite(ctx context.Context, statement string, args ...any) (sql.Result, error) {
	var result sql.Result
	err := s.WithImmediateTransaction(ctx, func(conn *sql.Conn) error {
		var err error
		result, err = conn.ExecContext(ctx, statement, args...)
		return err
	})
	return result, err
}
