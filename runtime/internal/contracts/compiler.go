package contracts

import (
	"github.com/xiron-runtime/xiron/runtime/internal/types"
	shared "github.com/xiron-runtime/xiron/shared/types/core"
)

type Compiler interface {
	Compile(assembly shared.Assembly) (*types.ExecutionBlueprint, error)
}
