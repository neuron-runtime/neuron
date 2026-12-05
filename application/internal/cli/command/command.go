package command

var (
	Neuron = "neuron"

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

	// CapabilityRuntime is the canonical command group for capability runtime
	// authoring and inspection. The older `capability runtime` path is a
	// deprecated alias kept for existing scripts.
	CapabilityRuntime = "capability-runtime"

	Capability               = "capability"
	CapabilityRuntimeAlias   = "runtime"
	CapabilityRuntimeList    = "list"
	CapabilityRuntimeInspect = "inspect [name@version]"

	CapabilityRuntimeBuild  = "build"
	CapabilityRuntimePack   = "pack <name@version>"
	CapabilityRuntimeVerify = "verify <archive|directory> [sha256]"

	// Builtins reports the capability runtimes the runtime provides without
	// installation.
	Builtins = "builtins [name]"

	Result = "result"

	Add    = "add [name@version]"
	Remove = "remove [name@version]"

	New = "new"
)
