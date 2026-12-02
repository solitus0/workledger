package cli

import (
	"fmt"
	"strings"

	"github.com/solitus0/workledger/internal/worklogs"
	"github.com/spf13/cobra"
)

func (a *app) newWorklogsScheduleCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use: "schedule", Short: "Manage date-specific workday settings",
		Annotations: commandAnnotations("usage.md#override-a-daily-schedule", 0),
		RunE:        func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(a.newWorklogsScheduleDateCommand(false), a.newWorklogsScheduleDateCommand(true))
	return cmd
}

func (a *app) newWorklogsScheduleDateCommand(write bool) *cobra.Command {
	var date, start, end, lunch, quota string
	var noLunch, clearStart, clearEnd, clearLunch, clearQuota, clearAll bool
	cmd := &cobra.Command{
		Use: "show --date YYYY-MM-DD", Short: "Show one date’s defaults, overrides, and effective schedule",
		Example: commandExamples("workledger worklogs schedule show --date 2026-12-02", "workledger worklogs schedule show --date 2026-12-02 --json"),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mode := a.outputMode(cmd)
			if date == "" {
				return a.fail(mode, 2, "validation_error", "supply --date YYYY-MM-DD", nil)
			}
			cfg, service, cleanup, err := a.loadService(mode, write, "worklogs schedule "+cmd.Name())
			if err != nil {
				return err
			}
			defer cleanup()

			var result worklogs.DaySchedule
			if write {
				flags := cmd.Flags()
				startSet, endSet, lunchSet, quotaSet := flags.Changed("day-start"), flags.Changed("day-end"), flags.Changed("lunch"), flags.Changed("quota")
				if clearAll && (startSet || endSet || lunchSet || quotaSet || noLunch || clearStart || clearEnd || clearLunch || clearQuota) {
					return a.fail(mode, 2, "validation_error", "--clear-all must be used by itself", nil)
				}
				if startSet && clearStart || endSet && clearEnd || quotaSet && clearQuota ||
					lunchSet && (noLunch || clearLunch) || noLunch && clearLunch {
					return a.fail(mode, 2, "validation_error", "choose one setting or clear operation per schedule field", nil)
				}
				if lunchSet && !strings.Contains(lunch, "-") {
					return a.fail(mode, 2, "validation_error", "--lunch must use HH:MM-HH:MM. Use --no-lunch to disable lunch.", nil)
				}
				if noLunch {
					lunch = worklogs.ScheduleWithoutLunch
				}
				patch := worklogs.DaySchedulePatch{
					DayStart:     scheduleFlag(startSet, clearStart || clearAll, start),
					DayEnd:       scheduleFlag(endSet, clearEnd || clearAll, end),
					Lunch:        scheduleFlag(lunchSet || noLunch, clearLunch || clearAll, lunch),
					QuotaSeconds: scheduleFlag(false, clearQuota || clearAll, 0),
				}
				if quotaSet {
					seconds, err := worklogs.ParseScheduleQuota(quota)
					if err != nil {
						return a.handleWorklogError(mode, cfg, err)
					}
					patch.QuotaSeconds = scheduleFlag(true, false, seconds)
				}
				result, err = service.SetDaySchedule(cmd.Context(), cfg, date, patch, nil)
			} else {
				result, err = service.ShowDaySchedule(cmd.Context(), cfg, date)
			}
			if err != nil {
				return a.handleWorklogError(mode, cfg, err)
			}
			if mode == "json" {
				return a.writeJSON(result)
			}
			return a.renderDayScheduleTable(result)
		},
	}
	cmd.Flags().StringVar(&date, "date", "", "Local calendar date (YYYY-MM-DD, required)")
	if !write {
		return cmd
	}
	cmd.Use = "set --date YYYY-MM-DD [flags]"
	cmd.Short = "Save or clear overrides for one local date"
	cmd.Example = commandExamples(
		"workledger worklogs schedule set --date 2026-12-02 --day-start 10:00 --day-end 16:00 --quota 5h",
		"workledger worklogs schedule set --date 2026-12-02 --no-lunch --clear-quota",
		"workledger worklogs schedule set --date 2026-12-02 --clear-all",
	)
	cmd.Annotations = commandAnnotations("", recordActivity)
	cmd.Flags().StringVar(&start, "day-start", "", "Workday start (HH:MM)")
	cmd.Flags().StringVar(&end, "day-end", "", "Workday end (HH:MM)")
	cmd.Flags().StringVar(&lunch, "lunch", "", "Reserved lunch window (HH:MM-HH:MM)")
	cmd.Flags().BoolVar(&noLunch, "no-lunch", false, "Leave lunch unreserved")
	cmd.Flags().StringVar(&quota, "quota", "", "Daily quota as a whole-second Go duration (e.g. 6h30m or 0h)")
	cmd.Flags().BoolVar(&clearStart, "clear-day-start", false, "Inherit the default day start")
	cmd.Flags().BoolVar(&clearEnd, "clear-day-end", false, "Inherit the default day end")
	cmd.Flags().BoolVar(&clearLunch, "clear-lunch", false, "Inherit the default lunch")
	cmd.Flags().BoolVar(&clearQuota, "clear-quota", false, "Inherit the default quota")
	cmd.Flags().BoolVar(&clearAll, "clear-all", false, "Inherit all schedule defaults")
	return cmd
}

func scheduleFlag[T any](set, clear bool, value T) worklogs.ScheduleField[T] {
	field := worklogs.ScheduleField[T]{Changed: set || clear}
	if set {
		field.Value = &value
	}
	return field
}

func (a *app) renderDayScheduleTable(result worklogs.DaySchedule) error {
	lunch := func(settings worklogs.ContextSettings) string {
		if settings.LunchOmitted {
			return "None (outside workday)"
		}
		if settings.Lunch == nil {
			return "None"
		}
		return settings.Lunch.Start + "-" + settings.Lunch.End
	}
	saved := func(value *string) string {
		if value == nil {
			return "Inherit"
		}
		if *value == worklogs.ScheduleWithoutLunch {
			return "None"
		}
		return *value
	}
	quota := func(seconds int) string { return fmt.Sprintf("%ds", seconds) }
	savedQuota := "Inherit"
	if result.Overrides.QuotaSeconds != nil {
		savedQuota = quota(*result.Overrides.QuotaSeconds)
	}
	defaults, effective := result.Defaults, result.Effective
	rows := [][]string{
		{result.Date, "Day start", defaults.DayStart, saved(result.Overrides.DayStart), effective.DayStart},
		{result.Date, "Day end", defaults.DayEnd, saved(result.Overrides.DayEnd), effective.DayEnd},
		{result.Date, "Lunch", lunch(defaults), saved(result.Overrides.Lunch), lunch(effective)},
		{result.Date, "Quota", quota(defaults.DailyMinimumQuotaSeconds), savedQuota, quota(effective.DailyMinimumQuotaSeconds)},
	}
	if err := renderTable(a.stdout, []string{"DATE", "FIELD", "DEFAULT", "OVERRIDE", "EFFECTIVE"}, rows); err != nil {
		return err
	}
	for _, issue := range result.Issues {
		if _, err := fmt.Fprintln(a.stderr, issue.Message); err != nil {
			return err
		}
	}
	return nil
}
