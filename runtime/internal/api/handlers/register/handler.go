package register

import (
	"github.com/xiron-runtime/xiron/runtime/internal/assembly"
	"github.com/xiron-runtime/xiron/runtime/internal/instance"
	"github.com/xiron-runtime/xiron/runtime/internal/planner"
)

type Handler struct {
	instances  *instance.Manager
	assemblies *assembly.Repository
	compiler   *planner.Compiler
}

func New(instances *instance.Manager, assemblies *assembly.Repository, compiler *planner.Compiler) *Handler {
	return &Handler{instances: instances, assemblies: assemblies, compiler: compiler}
}
