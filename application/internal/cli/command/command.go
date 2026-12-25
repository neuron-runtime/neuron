package command

var (
	Xiron = "xiron"

	Run = "run [instance-id|assembly-key]"

	Init = "init [Target]"

	Instance       = "instance"
	InstanceList   = "list [instance-id]"
	InstanceRemove = "remove [instance-id|assembly-key]"
	InstanceClear  = "clear"
	InstanceCancel = "cancel <instance-id> <execution-id>"
	InstanceSignal = "signal <execution-id> <signal-name>"

	Register = "register"

	// Build is the canonical command that takes a project from source to a
	// registered, runnable assembly. `register` is its deprecated alias.
	Build = "build"

	Version = "version"

	Daemon = "daemon"

	// Executor is the canonical command group for executor
	// authoring and inspection. The older `executor` path is a
	// deprecated alias kept for existing scripts.
	Executor = "executor"

	Capability      = "capability"
	ExecutorAlias   = "runtime"
	ExecutorList    = "list"
	ExecutorInspect = "inspect [name@version]"

	ExecutorBuild  = "build"
	ExecutorPack   = "pack <name@version>"
	ExecutorVerify = "verify <archive|directory> [sha256]"

	// Builtins reports the executors the runtime provides without
	// installation.
	Builtins = "builtins [name]"

	Result = "result"

	Add    = "add [name@version]"
	Remove = "remove [name@version]"

	New = "new"
)
