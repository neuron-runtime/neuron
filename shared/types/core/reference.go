package core

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	// maxValueRefDepth bounds how many nodes can appear on one reference path.
	// The root counts as depth 1, so 64 nodes are accepted and 65 rejected.
	maxValueRefDepth = 64
	// maxValueRefNodes bounds the total number of nodes in one reference tree.
	maxValueRefNodes = 4096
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
// kind, a Capability identity exactly where the kind requires one, no path
// segment that cannot name a field, and recursively valid composite children
// within the depth/node budgets with no cycles.
func (r ValueRef) Validate() error {
	return ValidateValueRef(r, nil, 0, 0)
}

// Clone returns an independent copy of the reference. A plan must never share
// its path slice, array backing array, or object map with a registered
// assembly. Composite containers are copied recursively; a cycle is preserved
// rather than followed forever so that Validate can reject it.
func (r *ValueRef) Clone() *ValueRef {
	if r == nil {
		return nil
	}
	return r.clone(make(map[string]bool))
}

func (r *ValueRef) clone(visiting map[string]bool) *ValueRef {
	clone := *r
	clone.Path = append([]string(nil), r.Path...)

	if r.Items != nil {
		key := containerIdentity(ValueRefArray, r.Items)
		if visiting[key] {
			// Preserve the shared backing slice so a cycle survives cloning
			// and is reported by Validate instead of recursing without bound.
			clone.Items = r.Items
		} else {
			visiting[key] = true
			clone.Items = make([]ValueRef, len(r.Items))
			for i := range r.Items {
				child := r.Items[i].clone(visiting)
				clone.Items[i] = *child
			}
			delete(visiting, key)
		}
	}

	if r.Fields != nil {
		key := containerIdentity(ValueRefObject, r.Fields)
		if visiting[key] {
			clone.Fields = r.Fields
		} else {
			visiting[key] = true
			clone.Fields = make(map[string]ValueRef, len(r.Fields))
			for name, field := range r.Fields {
				child := field.clone(visiting)
				clone.Fields[name] = *child
			}
			delete(visiting, key)
		}
	}

	return &clone
}

// String renders the reference in the dialect its legacy form used, for
// diagnostics and error messages. Composite values render recursively, and
// object keys are sorted so output never depends on map iteration order.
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
	case ValueRefArray:
		items := make([]string, 0, len(r.Items))
		for _, item := range r.Items {
			items = append(items, item.String())
		}
		return "[" + strings.Join(items, ", ") + "]"
	case ValueRefObject:
		keys := make([]string, 0, len(r.Fields))
		for key := range r.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		fields := make([]string, 0, len(keys))
		for _, key := range keys {
			fields = append(fields, key+": "+r.Fields[key].String())
		}
		return "{" + strings.Join(fields, ", ") + "}"
	default:
		return ""
	}
}

// ReferencedCapabilities returns every Capability identity the reference reads
// from, deduplicated and sorted. Recursive composites contribute the
// capabilities of their nested leaves, which is how nested dependency edges
// are discovered from one expression.
func (r ValueRef) ReferencedCapabilities() []string {
	seenCapabilities := make(map[string]struct{})
	r.collectCapabilities(seenCapabilities, make(map[string]bool))

	capabilities := make([]string, 0, len(seenCapabilities))
	for capability := range seenCapabilities {
		capabilities = append(capabilities, capability)
	}
	sort.Strings(capabilities)
	return capabilities
}

func (r ValueRef) collectCapabilities(seen map[string]struct{}, visiting map[string]bool) {
	key := r.containerIdentity()
	if key != "" {
		if visiting[key] {
			return
		}
		visiting[key] = true
		defer delete(visiting, key)
	}
	if r.Kind == ValueRefCapabilityResult || r.Kind == ValueRefCapabilityParams {
		if r.Capability != "" {
			seen[r.Capability] = struct{}{}
		}
	}
	for _, child := range r.Children() {
		child.collectCapabilities(seen, visiting)
	}
}

// containerIdentity returns a stable identity for a composite node's backing
// container, or an empty string for a leaf. It is used only for cycle
// detection, where container identity matters rather than value equality.
func (r ValueRef) containerIdentity() string {
	switch r.Kind {
	case ValueRefArray:
		if r.Items != nil {
			return containerIdentity(ValueRefArray, r.Items)
		}
	case ValueRefObject:
		if r.Fields != nil {
			return containerIdentity(ValueRefObject, r.Fields)
		}
	}
	return ""
}

func containerIdentity(kind ValueRefKind, container any) string {
	return fmt.Sprintf("%s:%p", kind, container)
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
// the payload fields the kind requires, valid path segments, depth ≤ 64, total
// node count ≤ 4096, and no cycles. The visited map is the DFS path set used for
// cycle detection; pass nil on the first call. depth and nodeCount are the
// caller's starting offsets (normally zero); the root itself counts as depth 1
// and node 1.
func ValidateValueRef(r ValueRef, visited map[string]bool, depth, nodeCount int) error {
	if visited == nil {
		visited = make(map[string]bool)
	}
	state := &valueRefValidation{visited: visited, nodes: nodeCount}
	return validateValueRef(r, state, depth)
}

type valueRefValidation struct {
	visited map[string]bool
	nodes   int
}

func validateValueRef(r ValueRef, state *valueRefValidation, depth int) error {
	depth++
	state.nodes++
	if depth > maxValueRefDepth {
		return fmt.Errorf("value ref depth %d exceeds maximum of %d", depth, maxValueRefDepth)
	}
	if state.nodes > maxValueRefNodes {
		return fmt.Errorf("value ref node count %d exceeds maximum of %d", state.nodes, maxValueRefNodes)
	}

	key := r.containerIdentity()
	if key != "" {
		if state.visited[key] {
			return fmt.Errorf("value ref contains a cycle at %s", r.Kind)
		}
		state.visited[key] = true
		defer delete(state.visited, key)
	}

	switch r.Kind {
	case ValueRefCapabilityResult, ValueRefCapabilityParams:
		if r.Capability == "" {
			return fmt.Errorf("%s reference requires a capability identity", r.Kind)
		}
		if r.Items != nil || r.Fields != nil {
			return fmt.Errorf("%s reference must not carry composite items or fields", r.Kind)
		}
	case ValueRefAssemblyParams, ValueRefVariable, ValueRefLiteral:
		if r.Capability != "" {
			return fmt.Errorf("%s reference must not carry a capability identity", r.Kind)
		}
		if r.Items != nil || r.Fields != nil {
			return fmt.Errorf("%s reference must not carry composite items or fields", r.Kind)
		}
		if r.Kind == ValueRefLiteral && IsCompositeLiteralValue(r.Value) {
			return fmt.Errorf("literal reference must not contain array or object values; use the array or object kind")
		}
	case ValueRefArray:
		if r.Capability != "" || len(r.Path) > 0 || r.Value != nil {
			return fmt.Errorf("%s reference must not carry scalar leaf payloads", r.Kind)
		}
		if r.Items == nil {
			return fmt.Errorf("array reference requires items")
		}
		if r.Fields != nil {
			return fmt.Errorf("array reference must not carry object fields")
		}
	case ValueRefObject:
		if r.Capability != "" || len(r.Path) > 0 || r.Value != nil {
			return fmt.Errorf("%s reference must not carry scalar leaf payloads", r.Kind)
		}
		if r.Fields == nil {
			return fmt.Errorf("object reference requires fields")
		}
		if r.Items != nil {
			return fmt.Errorf("object reference must not carry array items")
		}
		for name := range r.Fields {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("object reference field names must be non-empty")
			}
		}
	default:
		return fmt.Errorf("unknown reference kind %q", r.Kind)
	}
	for _, segment := range r.Path {
		if !isPathSegment(segment) {
			return fmt.Errorf("%s reference path contains an invalid segment %q", r.Kind, segment)
		}
	}

	for _, child := range r.Children() {
		if err := validateValueRef(child, state, depth); err != nil {
			return err
		}
	}

	return nil
}

// Children returns the immediate child ValueRefs of this node. Object fields
// are ordered deterministically so validation errors do not depend on map
// iteration order.
func (r ValueRef) Children() []ValueRef {
	var children []ValueRef
	if r.Kind == ValueRefArray {
		children = append(children, r.Items...)
	}
	if r.Kind == ValueRefObject {
		keys := make([]string, 0, len(r.Fields))
		for key := range r.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			children = append(children, r.Fields[key])
		}
	}
	return children
}

// ValueRefToParam converts a ValueRef into a concrete param value suitable for
// planner/scheduler dispatch. Recursive array/object references resolve into
// []any/map[string]any; missing sources and fields are reported rather than
// collapsed into null.
func ValueRefToParam(ref ValueRef, results map[string]any, params map[string]any) (any, error) {
	return valueRefToParam(ref, results, params, 0)
}

func valueRefToParam(ref ValueRef, results map[string]any, params map[string]any, depth int) (any, error) {
	if depth > maxValueRefDepth {
		return nil, fmt.Errorf("value ref depth %d exceeds maximum of %d", depth, maxValueRefDepth)
	}
	switch ref.Kind {
	case ValueRefCapabilityResult:
		capResult, ok := results[ref.Capability]
		if !ok {
			return nil, ErrNotTerminal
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
	case ValueRefArray:
		items := make([]any, 0, len(ref.Items))
		for _, item := range ref.Items {
			value, err := valueRefToParam(item, results, params, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		return items, nil
	case ValueRefObject:
		fields := make(map[string]any, len(ref.Fields))
		for name, field := range ref.Fields {
			value, err := valueRefToParam(field, results, params, depth+1)
			if err != nil {
				return nil, err
			}
			fields[name] = value
		}
		return fields, nil
	case ValueRefVariable:
		return nil, fmt.Errorf("%s references are not resolvable: no variable provider is registered", ref.Kind)
	default:
		return nil, fmt.Errorf("unknown reference kind %q", ref.Kind)
	}
}

// ErrNotTerminal reports that a reference cannot be resolved yet because the
// execution it reads from has not reached a terminal state. It is not used for
// composite reference kinds: arrays and objects are resolvable values.
var ErrNotTerminal = errors.New("value ref is non-terminal; cannot resolve to a single value")

// ValueRefFromResult converts a structured ValueRef from an execution result
// into the concrete value the caller receives. Composite references resolve
// recursively; ErrNotTerminal is reserved for callers that observe a genuinely
// non-terminal execution.
func ValueRefFromResult(ref ValueRef, results map[string]any, params map[string]any) (any, error) {
	return ValueRefToParam(ref, results, params)
}

// IsCompositeLiteralValue reports whether a literal ValueRef payload is an
// array/object container. Composite containers must be represented as
// ValueRefArray/ValueRefObject nodes, not wrapped inside a literal leaf.
func IsCompositeLiteralValue(value any) bool {
	if value == nil {
		return false
	}
	switch value.(type) {
	case map[string]any, []any, []ValueRef, map[string]ValueRef:
		return true
	default:
		return reflectValueIsComposite(value)
	}
}

func reflectValueIsComposite(value any) bool {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array:
		return true
	default:
		return false
	}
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
