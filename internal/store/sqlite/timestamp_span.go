package sqlite

import (
	"strings"
	"time"
)

// TimestampSpan is a half-open range over timestamps stored as UTC RFC3339.
// A nil endpoint is unbounded.
type TimestampSpan struct {
	FromInclusive *time.Time
	ToExclusive   *time.Time
}

// TimestampSpanPredicate matches any of the spans. Column must be a fixed SQL
// identifier supplied by the query author. An empty predicate is unfiltered.
func TimestampSpanPredicate(column string, spans []TimestampSpan) (string, []any) {
	if len(spans) == 0 {
		return "", nil
	}
	bounds := make([]string, 0, len(spans))
	args := make([]any, 0, 2*len(spans))
	for _, span := range spans {
		// Bounds outside the four-digit RFC3339 years must be compared
		// chronologically before using the indexed text representation.
		if span.FromInclusive != nil && span.FromInclusive.UTC().Year() > 9999 ||
			span.ToExclusive != nil && span.ToExclusive.UTC().Year() < 0 {
			continue
		}
		var parts []string
		if span.FromInclusive != nil && span.FromInclusive.UTC().Year() >= 0 {
			parts = append(parts, column+" >= ?")
			args = append(args, RFC3339UTC(*span.FromInclusive))
		}
		if span.ToExclusive != nil && span.ToExclusive.UTC().Year() <= 9999 {
			parts = append(parts, column+" < ?")
			args = append(args, RFC3339UTC(*span.ToExclusive))
		}
		if len(parts) == 0 {
			return "", nil
		}
		bounds = append(bounds, "("+strings.Join(parts, " AND ")+")")
	}
	switch len(bounds) {
	case 0:
		return "0", nil
	case 1:
		return bounds[0], args
	default:
		return "(" + strings.Join(bounds, " OR ") + ")", args
	}
}
