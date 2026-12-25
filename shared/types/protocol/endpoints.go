package protocol

import (
	"net/url"
	"regexp"
)

// The route table for the Xiron Engine local API.
//
// These templates are the single description of every endpoint in this file, and
// they are written in the named-wildcard form Go's ServeMux registers, because
// the server is what ultimately has to serve them. The client cannot use the
// templates directly -- it needs a concrete URL -- so every parameterized
// template a Go client consumes has a constructor below that substitutes the
// placeholders and escapes the values as path segments. A template with no Go
// client yet (the assembly routes) carries no constructor until one needs it.
//
// Both directions go through this one table on purpose. A client that
// hand-assembled a path, or a server that registered a literal, would agree with
// the other side only until one of them changed: nothing in the build would fail,
// and the mismatch would surface as a 404 or, worse, a silently dropped field.
const (
	HealthPath                = "/health"
	InstancesPath             = "/v1/instances"
	InstanceByIDPath          = "/v1/instances/{id}"
	ExecutePath               = "/v1/instances/{id}/executions"
	ExecutionByIDPath         = "/v1/instances/{id}/executions/{execID}"
	ExecutionEventsPath       = "/v1/instances/{id}/executions/{execID}/events"
	ExecutionEventsStreamPath = "/v1/instances/{id}/executions/{execID}/events/stream"
	CancelExecutionPath       = "/v1/instances/{id}/executions/{execID}/cancel"
	SignalExecutionPath       = "/v1/instances/{id}/executions/{execID}/signals/{signalName}"

	// ExecutionSignalPath is the primary signal route. It addresses the
	// execution directly; the owning instance is resolved from the durable
	// execution record rather than trusted from the URL. The instance-scoped
	// SignalExecutionPath above remains as a compatibility surface.
	ExecutionSignalPath = "/v1/executions/{id}/signals/{name}"

	// ExecutionResultPath scopes result retrieval to the owning instance. The
	// execution ID alone is not an authorization capability; requiring both IDs
	// lets the handler reject cross-instance lookups without disclosing results.
	ExecutionResultPath = "/v1/instances/{id}/executions/{execID}/result"

	// RunPath is the simple synchronous execution facade: one request in, one
	// Assembly result out. The advanced per-instance execution resources above
	// remain the way to start, observe, stream, or cancel execution.
	RunPath = "/v1/run"

	// Assemblies routes provide discovery and named execution of registered
	// Assemblies. The default Assembly can be addressed by the run endpoint
	// without a name, and named Assemblies use /v1/assemblies/{name}.
	AssembliesPath         = "/v1/assemblies"
	AssemblyByNamePath     = "/v1/assemblies/{name}"
	AssemblyRunPath        = "/v1/assemblies/{name}/run"
	AssemblyDefaultRunPath = "/v1/assemblies/run"

	WebSocketPath = "/v1/ws"

	RegisterPath = "/v1/register"
)

// AssemblySelectorParam names the query parameter that addresses the Assembly to
// run on the POST /v1/run facade. It is a protocol constant because both the
// client that writes it and the server that reads it have to agree on it.
const AssemblySelectorParam = "assembly"

// InstanceByID returns the path addressing a single instance.
func InstanceByID(instanceID string) string {
	return fillRoute(InstanceByIDPath, instanceID)
}

// InstanceExecutions returns the path addressing the execution collection of one
// instance.
func InstanceExecutions(instanceID string) string {
	return fillRoute(ExecutePath, instanceID)
}

// Run returns the URL for the synchronous execution facade, addressing the
// Assembly named by selector. The selector is carried as a query parameter
// rather than a path segment or body field: the body is reserved for the
// execution params alone, and the Assembly's identity stays in the URL where a
// caller can see it.
func Run(selector string) string {
	v := url.Values{}
	v.Set(AssemblySelectorParam, selector)
	return RunPath + "?" + v.Encode()
}

// ExecutionByID returns the path addressing a single execution.
func ExecutionByID(instanceID, executionID string) string {
	return fillRoute(ExecutionByIDPath, instanceID, executionID)
}

// ExecutionEvents returns the path addressing the persisted events of one
// execution.
func ExecutionEvents(instanceID, executionID string) string {
	return fillRoute(ExecutionEventsPath, instanceID, executionID)
}

// ExecutionEventsStream returns the path addressing the live event stream of one
// execution.
func ExecutionEventsStream(instanceID, executionID string) string {
	return fillRoute(ExecutionEventsStreamPath, instanceID, executionID)
}

// CancelExecution returns the path addressing the cancellation of one execution.
func CancelExecution(instanceID, executionID string) string {
	return fillRoute(CancelExecutionPath, instanceID, executionID)
}

// SignalExecution returns the path addressing the signaling of one execution's
// waiting capability through its owning instance (the compatibility route).
func SignalExecution(instanceID, executionID, signalName string) string {
	return fillRoute(SignalExecutionPath, instanceID, executionID, signalName)
}

// ExecutionResultURL returns the instance-scoped path addressing one execution result.
// Both identifiers are required because an execution ID is not an authorization capability.
func ExecutionResultURL(instanceID, executionID string) string {
	return fillRoute(ExecutionResultPath, instanceID, executionID)
}

// ExecutionSignal returns the path addressing the signaling of an execution
// directly. No instance is named: ownership is resolved from the execution.
func ExecutionSignal(executionID, signalName string) string {
	return fillRoute(ExecutionSignalPath, executionID, signalName)
}

// routePlaceholder matches a named wildcard in a route template. It is
// restricted to identifier-shaped names so that a literal brace in a future
// constant is not silently treated as a placeholder. Underscores are included
// because Go wildcard names are identifiers and the result route names its
// parameter {execution_id}.
var routePlaceholder = regexp.MustCompile(`\{[a-zA-Z][a-zA-Z0-9_]*\}`)

// fillRoute renders a route template by substituting its named placeholders, in
// order, with the given values escaped as single URL path segments.
//
// Escaping belongs here rather than at the call sites because the two halves have
// to happen together. A caller that formats a template by hand can escape one
// argument and forget another, and the codebase had already done exactly that:
// some execution paths escaped their IDs and others passed them through, so the
// same identifier was addressed inconsistently depending on the route.
//
// Substitution walks the template once instead of replacing placeholders in
// sequence. Repeated replacement would re-examine text a previous step had
// already substituted, so a value that managed to look like a placeholder could
// be expanded a second time.
func fillRoute(template string, values ...string) string {
	if len(values) == 0 {
		return template
	}
	next := 0
	return routePlaceholder.ReplaceAllStringFunc(template, func(name string) string {
		if next >= len(values) {
			// Leaving the placeholder in place makes a mismatched call visible in
			// the resulting path, instead of silently dropping the segment and
			// addressing a different resource than the caller named.
			return name
		}
		value := url.PathEscape(values[next])
		next++
		return value
	})
}

// Method joins an HTTP method to a route template, producing the pattern Go's
// ServeMux registers.
//
// It exists so a route's method and path are written as one expression. The space
// between them is part of ServeMux's pattern syntax rather than an accident, and
// spelling it out at every call site is how a method quietly ends up applied to
// the wrong path.
func Method(method, template string) string {
	return method + " " + template
}
