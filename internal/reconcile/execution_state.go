package reconcile

import (
	"time"

	sqlitestore "github.com/solitus0/workledger/internal/store/sqlite"
)

// A terminal success takes precedence over all later attempts. Within the
// same stored second, insertion order distinguishes a result from a new retry.
const effectivePlanItems = `,
	effective_items AS (
		SELECT
			i.*,
			a.attempt_state,
			a.message AS attempt_message,
			a.created_at AS attempt_created_at,
			CASE
				WHEN EXISTS (
					SELECT 1 FROM delivery_attempts success
					WHERE success.plan_item_id = i.id AND success.attempt_state = 'succeeded'
				) THEN 'succeeded'
				WHEN a.attempt_state = 'pending' AND a.created_at < ? THEN 'uncertain'
				ELSE COALESCE(a.attempt_state, 'not_attempted')
			END AS execution_state
		FROM selected_plans p
		JOIN saved_plan_items i ON i.plan_id = p.id
		LEFT JOIN delivery_attempts a ON a.rowid = (
			SELECT latest.rowid FROM delivery_attempts latest
			WHERE latest.plan_item_id = i.id
			ORDER BY latest.created_at DESC, latest.rowid DESC
			LIMIT 1
		)
	)`

func pendingCutoff(now time.Time) string {
	return sqlitestore.RFC3339UTC(now.Add(-15 * time.Minute))
}
