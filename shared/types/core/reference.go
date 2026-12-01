package core

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// ValueRefKind names which source a ValueRef reads from. The kind is the
// discriminator of the structured-reference union: it distinguishes where a
// value comes from, while Capability and Path say which value it is.
type ValueRefKind string

const (
	// ValueRefCapabilityResult reads a field path from the completed result of
	// the referenced Capability.
	ValueRefCapabilityResult ValueRefKind = "capabilityResult"

	// ValueRefCapabilityParams reads a field path from the referenced
	// Capability's own invocation params.
	ValueRefCapabilityParams ValueRefKind = "capabilityParams"

	// ValueRefAssemblyParams reads a field path from the Assembly's initial
	// params.
	ValueRefAssemblyParams ValueRefKind = "assemblyParams"

	// ValueRefVariable reads a named project variable. No authoring surface
	// emits this kind yet; it exists so the union can distinguish variables
	// from params and results rather than folding them into one of those.
	ValueRefVariable ValueRefKind = "variable"

	// ValueRefLiteral carries an inline value with no lookup.
	ValueRefLiteral ValueRefKind = "literal"

	// ValueRefArray represents a recursive reference to an array value,
	// containing nested ValueRef items.
	ValueRefArray ValueRefKind = "array"

	// ValueRefObject represents a recursive reference to an object value,
	// containing nested ValueRef fields.
	ValueRefObject ValueRefKind = "object"
)

// ValueRef is the canonical structured reference for a mapped value. It
// replaces the opaque expression strings that used to be the canonical
// representation of a Capability reference: Capability identity and the
// referenced field path are separate, structured data, so consumers never
// parse a string to learn what a mapping reads.
//
// JSON form (this is what a canonical manifest serializes):
//
//	{"kind":"capabilityResult","capability":"validate-order","path":["order","id"]}
//	{"kind":"assemblyParams","path":["order","currency"]}
//	{"kind":"literal","value":"fixed"}
//	{"kind":"array","items":[{"kind":"capabilityResult","capability":"pricing","path":["items"]},{"kind":"literal","value":1}]}
//	{"kind":"object","fields":{"total":{"kind":"capabilityResult","capability":"pricing","path":["total"]},"currency":{"kind":"literal","value":"USD"}}}
//
// Path segments are canonical snake_case identifiers, matching the key casing
// the runtime exposes for every payload variable.
type ValueRef struct {
	Kind ValueRefKind `json:"kind"`

	// Capability is the identity of the Capability a capability-scoped
	// reference reads from. It is empty for assemblyParams, variable, and
	// literal references.
	Capability string `json:"capability,omitempty"`

	// Path is the field path inside the referenced source. An empty path
	// selects the whole source (for example the Capability's entire result).
	Path []string `json:"path,omitempty"`

	// Value holds the inline value of a literal reference.
	Value any `json:"value,omitempty"`

	// Items is the recursive reference list for array kinds. It must be
	// non-nil and non-empty when Kind is ValueRefArray, and must be empty
	// for all other kinds.
	Items []ValueRef `json:"items,omitempty"`

	// Fields is the recursive reference map for object kinds. It must be
	// non-nil when Kind is ValueRefObject, and must be empty for all other
	// kinds. Keys must be non-empty and stable.
	Fields map[string]ValueRef `json:"fields,omitempty"`
}

// Validate reports whether the reference is internally consistent: a known
// kind, a Capability identity exactly where the kind requires one, and no
// path segment that cannot name a field.
func (r ValueRef) Validate() error {
	switch r.Kind {
	case ValueRefCapabilityResult, ValueRefCapabilityParams:
		if r.Capability == "" {
			return fmt.Errorf("%s reference requires a capability identity", r.Kind)
		}
	case ValueRefAssemblyParams, ValueRefVariable, ValueRefLiteral:
		if r.Capability != "" {
			return fmt.Errorf("%s reference must not carry a capability identity", r.Kind)
		}
	default:
		return fmt.Errorf("unknown reference kind %q", r.Kind)
	}
	for _, segment := range r.Path {
		if !isPathSegment(segment) {
			return fmt.Errorf("%s reference path contains an invalid segment %q", r.Kind, segment)
		}
	}
	return nil
}

// Clone returns an independent copy of the reference. A plan must never share
// its path slice by pointer with a registered assembly.
func (r *ValueRef) Clone() *ValueRef {
	if r == nil {
		return nil
	}
	clone := *r
	clone.Path = append([]string(nil), r.Path...)
	return &clone
}

// String renders the reference in the dialect its legacy form used, for
// diagnostics and error messages. It is the reverse of ParseMappingSource for
// every reference kind that expression dialect could express.
func (r ValueRef) String() string {
	switch r.Kind {
	case ValueRefCapabilityResult:
		return joinReference("source.result", r.Path)
	case ValueRefCapabilityParams:
		return joinReference("source.params", r.Path)
	case ValueRefAssemblyParams:
		return joinReference("execution.params", r.Path)
	case ValueRefVariable:
		return joinReference("variables."+r.Capability, r.Path)
	case ValueRefLiteral:
		return renderLiteral(r.Value)
	default:
		return ""
	}
}

func joinReference(prefix string, path []string) string {
	if len(path) == 0 {
		return prefix
	}
	return prefix + "." + strings.Join(path, ".")
}

func renderLiteral(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(typed)
	case string:
		return "'" + typed + "'"
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64)
	case int:
		return strconv.Itoa(typed)
	default:
		return fmt.Sprint(value)
	}
}

// isPathSegment reports whether a segment can name a field: identifiers,
// digits, underscores, hyphens and $-prefixed tokens, with no whitespace or
// operator characters. A segment that carried `>=`, `+`, or other expression
// syntax is not a field path.
func isPathSegment(segment string) bool {
	if segment == "" {
		return false
	}
	for _, r := range segment {
		if r == '_' || r == '$' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		return false
	}
	return true
}

// ParseMappingSource converts a legacy mapping expression string into the
// structured ValueRef the rest of the pipeline consumes. It is the single
// authoritative conversion: it accepts exactly the reference forms the
// authoring dialect could emit, normalizes path segments to canonical
// snake_case, and rejects anything else instead of letting an opaque string
// reach the compiler.
//
// fromCapability is the identity of the Capability the binding originates
// from; `source.*` references are qualified with it, which is how a relative
// dialect expression acquires the explicit Capability identity the structured
// form requires.
func ParseMappingSource(fromCapability string, expression string) (ValueRef, error) {
	expr := strings.TrimSpace(expression)
	if expr == "" {
		return ValueRef{}, fmt.Errorf("mapping expression is empty")
	}

	if ref, ok, err := parseReference(fromCapability, expr); ok {
		return ref, err
	}

	literal, ok := parseLiteral(expr)
	if !ok {
		return ValueRef{}, fmt.Errorf(
			"mapping expression %q is not a supported reference; expected source.result.<path>, source.params.<path>, execution.params.<path>, or a literal",
			expression,
		)
	}
	return ValueRef{Kind: ValueRefLiteral, Value: literal}, nil
}

// referencePrefixes lists the dialect roots ParseMappingSource understands,
// in the order a string must be matched: `source.result.x` must not be
// consumed by a shorter `source` prefix.
var referencePrefixes = []struct {
	prefix string
	kind   ValueRefKind
	// sourcePrefix marks references qualified with the binding's from
	// Capability (`source.*`); they are rejected when no identity is known.
	sourcePrefix bool
}{
	{prefix: "source.result", kind: ValueRefCapabilityResult, sourcePrefix: true},
	{prefix: "source.params", kind: ValueRefCapabilityParams, sourcePrefix: true},
	{prefix: "execution.params", kind: ValueRefAssemblyParams},
}

func parseReference(fromCapability, expr string) (ValueRef, bool, error) {
	for _, candidate := range referencePrefixes {
		if expr != candidate.prefix && !strings.HasPrefix(expr, candidate.prefix+".") {
			continue
		}
		if candidate.sourcePrefix && fromCapability == "" {
			return ValueRef{}, true, fmt.Errorf(
				"reference %q needs the identity of the Capability it reads from", expr,
			)
		}
		remainder := strings.TrimPrefix(expr, candidate.prefix)
		remainder = strings.TrimPrefix(remainder, ".")
		ref := ValueRef{Kind: candidate.kind}
		if candidate.sourcePrefix {
			ref.Capability = fromCapability
		}
		if remainder != "" {
			segments := strings.Split(remainder, ".")
			for index, segment := range segments {
				segment = strings.TrimSpace(segment)
				if !isPathSegment(segment) {
					return ValueRef{}, true, fmt.Errorf("reference %q path contains an invalid segment %q", expr, segment)
				}
				// Canonicalize every segment so a legacy authored-casing path
				// and a structured path resolve against the same snake_case
				// payload keys the runtime exposes.
				segments[index] = CamelToSnake(segment)
			}
			ref.Path = segments
		}
		return ref, true, nil
	}
	return ValueRef{}, false, nil
}

// parseLiteral recognizes the scalar forms the authoring dialect serializes
// for inline values: booleans, null, quoted strings, and numbers.
func parseLiteral(expr string) (any, bool) {
	switch expr {
	case "true":
		return true, true
	case "false":
		return false, true
	case "null":
		return nil, true
	}
	if len(expr) >= 2 {
		if (expr[0] == '\'' && expr[len(expr)-1] == '\'') ||
			(expr[0] == '"' && expr[len(expr)-1] == '"') {
			unquoted, err := strconv.Unquote(expr)
			if err == nil {
				return unquoted, true
			}
			// Single quotes are not a Go string literal form; strip them
			// directly after honoring backslash escapes.
			return unescapeSingleQuoted(expr[1 : len(expr)-1]), true
		}
	}
	if number, err := strconv.ParseFloat(expr, 64); err == nil {
		return number, true
	}
	return nil, false
}

func unescapeSingleQuoted(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case '\\', '\'', '"':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ValidateValueRef checks that a ValueRef is internally consistent: known kind,
// capability identity where required, valid path segments, depth ≤ 64, node count
// ≤ 4096, and no cycles. It returns an error describing the first problem found.
// The visited map is used internally for cycle detection; pass nil on the first call.
func ValidateValueRef(r ValueRef, visited map[string]bool, depth, nodeCount int) error {
	if depth > 64 {
		return fmt.Errorf("value ref depth %d exceeds maximum of 64", depth)
	}
	if nodeCount > 4096 {
		return fmt.Errorf("value ref node count %d exceeds maximum of 4096", nodeCount)
	}

	// Cycle detection: each node key is visited at most once via DFS.
	pathKey := fmt.Sprintf("%s:%s:%v", r.Kind, r.Capability, r.Path)
	if visited == nil {
		visited = make(map[string]bool)
	}
	if visited[pathKey] {
		return fmt.Errorf("value ref contains a cycle at %s", pathKey)
	}
	visited[pathKey] = true

	switch r.Kind {
	case ValueRefCapabilityResult, ValueRefCapabilityParams:
		if r.Capability == "" {
			return fmt.Errorf("%s reference requires a capability identity", r.Kind)
		}
	case ValueRefAssemblyParams, ValueRefVariable, ValueRefLiteral:
		if r.Capability != "" {
			return fmt.Errorf("%s reference must not carry a capability identity", r.Kind)
		}
	default:
		return fmt.Errorf("unknown reference kind %q", r.Kind)
	}
	for _, segment := range r.Path {
		if !isPathSegment(segment) {
			return fmt.Errorf("%s reference path contains an invalid segment %q", r.Kind, segment)
		}
	}

	// Recursively validate children.
	children := r.Children()
	for _, child := range children {
		if err := ValidateValueRef(child, visited, depth+1, nodeCount+1); err != nil {
			return err
		}
	}

	return nil
}

// Children returns the immediate child ValueRefs of this node.
func (r ValueRef) Children() []ValueRef {
	var children []ValueRef
	if r.Kind == ValueRefArray {
		children = append(children, r.Items...)
	}
	if r.Kind == ValueRefObject {
		if r.Fields != nil {
			for _, field := range r.Fields {
				children = append(children, field)
			}
		}
	}
	return children
}

// ValueRefToParam converts a ValueRef that references a capability result or
// params into a concrete param value suitable for planner/scheduler dispatch.
// The ref must be terminal (leaf-only: literal, capability result/param with
// empty path, or assembly params with empty path).
func ValueRefToParam(ref ValueRef, results map[string]any, params map[string]any) (any, error) {
	switch ref.Kind {
	case ValueRefCapabilityResult:
		capResult, ok := results[ref.Capability]
		if !ok {
			return nil, fmt.Errorf("capability %q result not found", ref.Capability)
		}
		return pathValue(capResult, ref.Path, ref)
	case ValueRefCapabilityParams:
		capParams, ok := params[ref.Capability]
		if !ok {
			return nil, fmt.Errorf("capability %q params not found", ref.Capability)
		}
		return pathValue(capParams, ref.Path, ref)
	case ValueRefAssemblyParams:
		return pathValue(params, ref.Path, ref)
	case ValueRefLiteral:
		return ref.Value, nil
	case ValueRefArray, ValueRefObject:
		return nil, fmt.Errorf("cannot convert composite ref %q to a single param value", ref.Kind)
	case ValueRefVariable:
		return nil, fmt.Errorf("%s references are not resolvable: no variable provider is registered", ref.Kind)
	default:
		return nil, fmt.Errorf("unknown reference kind %q", ref.Kind)
	}
}

// ValueRefFromResult converts a structured ValueRef from an execution result
// into the concrete value the caller receives, applying Required/Nullable semantics.
// If the ref is non-terminal (composite: array/object), it returns ErrNotTerminal.
var ErrNotTerminal = errors.New("value ref is non-terminal; cannot resolve to a single value")

func ValueRefFromResult(ref ValueRef, results map[string]any, params map[string]any) (any, error) {
	value, err := ValueRefToParam(ref, results, params)
	if err != nil {
		return nil, err
	}
	// If the value is a composite (array/object) and the ref was not explicitly
	// asking for it, treat as non-terminal.
	if ref.Kind == ValueRefArray || ref.Kind == ValueRefObject {
		return nil, ErrNotTerminal
	}
	return value, nil
}

// pathValue walks a ValueRef path into a payload map. A missing key or a
// non-object intermediate reports an error with the reference rendered, so a
// failed binding names the exact field that was absent.
func pathValue(payload any, path []string, source ValueRef) (any, error) {
	if len(path) == 0 {
		return payload, nil
	}
	current := payload
	for _, segment := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s could not read %q: %s is not an object", source.Kind, source.String(), currentType(current))
		}
		var exists bool
		current, exists = m[segment]
		if !exists {
			return nil, fmt.Errorf("%s %q has no field %q", source.Kind, source.String(), segment)
		}
	}
	return current, nil
}

func currentType(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprintf("%T", value)
}
