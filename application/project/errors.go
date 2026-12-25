package project

import "errors"

// ImplicitExecutorRoot is the canonical project-scoped directory for
// locally-authored executors. It is always a local executor search root, so
// executors placed there resolve without any registry configuration.
const ImplicitExecutorRoot = "xiron/executors"

var (
	ErrInvalidAssembly   = errors.New("invalid assemblies definition")
	ErrInvalidCapability = errors.New("invalid capability definition")
	ErrInvalidBinding    = errors.New("invalid binding definition")
	ErrCircularReference = errors.New("circular project reference")
	ErrNotRegistered     = errors.New("project is not registered")
	ErrNotBuilt          = errors.New("project has not been built")
)
