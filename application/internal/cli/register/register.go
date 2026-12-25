// Package register implements the deprecated `xiron register` command. It is
// an alias of `xiron build`, kept so existing workflows, scripts, and
// documentation keep working during the rename. The alias prints a deprecation
// notice and delegates to the `build` handler unchanged.
package register

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/xiron-runtime/xiron/application/internal/cli/build"
	"github.com/xiron-runtime/xiron/application/internal/cli/command"
)

// New returns the deprecated `xiron register` command, an alias of
// `xiron build`.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   command.Register,
		Short: "Deprecated: use `xiron build`",
		Long: "Build the project for the given authoring language, compile the resulting " +
			".xiron/manifest.json to a core.Assembly, resolve and freeze the exact executor set, " +
			"and register the compiled assembly with the Xiron runtime. " +
			"\n\nDeprecated: this command is an alias of `xiron build` and will be removed.",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintln(cmd.ErrOrStderr(), "xiron: `xiron register` is deprecated, use `xiron build`")
			return build.Handler(cmd, args)
		},
	}

	f := cmd.Flags()
	f.StringP("lang", "l", "", "project authoring language (yaml, yml, typescript, ts)")
	f.StringP("root", "r", "", "project root (defaults to the current directory)")

	return cmd
}
