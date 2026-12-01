package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

func writeManual(w io.Writer, cmd *cobra.Command, url string) error {
	var page strings.Builder
	fmt.Fprintf(&page, ".TH %s 1\n.SH NAME\n", strings.ToUpper(strings.ReplaceAll(cmd.CommandPath(), " ", "-")))
	manualText(&page, cmd.CommandPath()+" - "+cmd.Short)
	fmt.Fprintln(&page, ".SH SYNOPSIS")
	manualText(&page, cmd.UseLine())
	if cmd.Long != "" {
		fmt.Fprintln(&page, ".SH DESCRIPTION")
		manualText(&page, cmd.Long)
	}
	fmt.Fprintln(&page, ".SH OPTIONS\n.nf")
	cmd.InitDefaultHelpFlag()
	cmd.InheritedFlags()
	manualText(&page, cmd.Flags().FlagUsagesWrapped(80))
	fmt.Fprintln(&page, ".fi")
	if cmd.Example != "" {
		fmt.Fprintln(&page, ".SH EXAMPLES\n.nf")
		manualText(&page, cmd.Example)
		fmt.Fprintln(&page, ".fi")
	}
	fmt.Fprintln(&page, ".SH DOCUMENTATION")
	manualText(&page, url)
	_, err := io.WriteString(w, page.String())
	return err
}

func manualText(w *strings.Builder, value string) {
	for _, line := range strings.Split(strings.TrimRight(value, "\n"), "\n") {
		if strings.HasPrefix(line, ".") || strings.HasPrefix(line, "'") {
			w.WriteString(`\&`)
		}
		fmt.Fprintln(w, strings.ReplaceAll(line, `\`, `\e`))
	}
}
