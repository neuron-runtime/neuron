package version

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/xiron-runtime/xiron/application/internal/cli/command"
	xironversion "github.com/xiron-runtime/xiron/shared/version"
)

func New() *cobra.Command {
	return &cobra.Command{
		Use:   command.Version,
		Short: "Print the Xiron CLI version",
		Long:  "Print the version of the Xiron CLI installed on this machine.",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Printf("xiron %s\n", xironversion.String())
			return nil
		},
	}
}
