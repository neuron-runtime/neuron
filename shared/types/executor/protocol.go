package executor

// Request is the stdin payload handed to a one-shot executor
// process. Runtimes read a single JSON document from stdin, execute, and
// write a single JSON Response document to stdout.
type Request struct {
	// Params carries the resolved execution params for the capability. Keys
	// map to the capability's declared params.
	Params map[string]any `json:"params"`

	// Resume is an additive field carrying the input that resumes a suspended
	// execution. It is nil for a first invocation. Runtimes that predate the
	// suspend extension ignore the absent field, so its presence does not
	// change the wire shape seen by an old runtime.
	Resume *ResumeInput `json:"resume,omitempty"`
}

// Response is the stdout payload produced by a one-shot executor
// process. Runtimes must write exactly one JSON Response document to stdout
// and exit zero on success.
type Response struct {
	// Result carries the results of the execution. Keys map to the
	// capability's declared result fields.
	Result map[string]any `json:"result"`

	// Error, when present, records a controlled failure. The runtime may
	// still exit zero after reporting an error this way; Xiron Engine treats a
	// non-empty Error as an execution failure and surfaces it downstream.
	Error string `json:"error,omitempty"`

	// Suspend is an additive field carrying the reason a capability suspended
	// and what resumes it. It is mutually exclusive with a non-empty Result or
	// Error. Because it is a pointer with omitempty, an old runtime's Response
	// decodes with Suspend == nil and behaves exactly as before this extension.
	Suspend *Suspend `json:"suspend,omitempty"`
}

// The Request.resume and Response.suspend fields are additive extensions of the
// stdin/stdout JSON envelope (see suspend.go). Both are optional pointers with
// omitempty: absent fields preserve the original wire shape and decoding
// behavior, so old runtimes and old hosts remain compatible. Transport
// boundaries are responsible for validating these untrusted fields before they
// reach the execution domain.

// Environment variables injected into a executor process by the
// runtime backend.
const (
	// EnvProtocol declares the expected protocol version.
	EnvProtocol = "XIRON_EXECUTOR_PROTOCOL"

	// EnvType is the executor type (logical name) being executed.
	EnvType = "XIRON_EXECUTOR_TYPE"

	// EnvVersion is the exact resolved version of the executor.
	EnvVersion = "XIRON_EXECUTOR_VERSION"

	// EnvDigest is the immutable artifact digest for the exact installed generation.
	EnvDigest = "XIRON_EXECUTOR_DIGEST"

	// EnvGenerationPinFD identifies the inherited generation-pin file descriptor.
	// The process provider sets it only for a worker whose artifact generation is pinned.
	EnvGenerationPinFD = "XIRON_GENERATION_PIN_FD"

	// EnvGenerationPinPath is the exact lock-file path corresponding to an inherited
	// generation-pin descriptor. Workers compare descriptor identity with this path.
	EnvGenerationPinPath = "XIRON_GENERATION_PIN_PATH"

	// EnvGenerationPinType, EnvGenerationPinVersion, and EnvGenerationPinDigest
	// describe the immutable generation associated with EnvGenerationPinFD.
	EnvGenerationPinType    = "XIRON_GENERATION_PIN_TYPE"
	EnvGenerationPinVersion = "XIRON_GENERATION_PIN_VERSION"
	EnvGenerationPinDigest  = "XIRON_GENERATION_PIN_DIGEST"

	// EnvGenerationPinStoreRoot is the trusted executor store root.
	// SDK workers use it to independently acquire the exact generation lock
	// when the operating system does not support descriptor lock transfer.
	EnvGenerationPinStoreRoot = "XIRON_GENERATION_PIN_STORE_ROOT"

	// EnvSocket is the Unix domain socket path a gRPC executor must
	// bind. The runtime creates the socket directory, so the executor
	// never chooses this path itself.
	EnvSocket = "XIRON_EXECUTOR_SOCKET"

	// EnvReady is the file a gRPC executor creates once its server is
	// accepting connections. The runtime polls for this file rather than
	// sleeping, so a slow start does not become a fixed startup delay.
	EnvReady = "XIRON_EXECUTOR_READY"
)
