package manifest

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/neuron-runtime/neuron/shared/types/core"
)

// Canonicalize rewrites an authored manifest in place so identifier keys
// follow the canonical snake_case convention and binding mappings carry
// structured sources instead of legacy mapping-expression strings. It also
// canonicalizes assembly result field sources into structured ValueRef forms.
func Canonicalize(m *Assembly) (*Assembly, error) {
	if m == nil {
		return nil, nil
	}
	for i := range m.Bindings {
		c := &m.Bindings[i]
		for j := range c.Mappings {
			c.Mappings[j].Target = core.CamelToSnake(c.Mappings[j].Target)
			if err := canonicalizeMappingSource(c, j); err != nil {
				return nil, err
			}
		}
		for j := range c.Validations {
			c.Validations[j].Expression = canonicalizeExpression(c.Validations[j].Expression)
		}
	}
	// Assembly result mappings carry structured sources exactly like binding
	// mappings: normalize every path segment to the canonical snake_case the
	// runtime exposes, so one spelling reaches the compiler no matter which
	// authoring surface wrote it.
	if m.Result != nil {
		for i := range m.Result.Fields {
			source := m.Result.Fields[i].Source
			if source == nil {
				continue
			}
			if source.Kind == "" && source.Capability != "" && len(source.Path) > 0 {
				// Legacy: no Kind set but capability + path present; canonicalize
				// the expression into a structured ValueRef.
				ref, err := core.ParseMappingSource(source.Capability, "source.result."+strings.Join(source.Path, "."))
				if err != nil {
					return nil, fmt.Errorf("result field %q source: %w", m.Result.Fields[i].Name, err)
				}
				source = &ref
				m.Result.Fields[i].Source = source
			}
			if err := canonicalizeValueRef(source); err != nil {
				return nil, fmt.Errorf("result field %q source: %w", m.Result.Fields[i].Name, err)
			}
			if err := source.Validate(); err != nil {
				return nil, fmt.Errorf("result field %q source: %w", m.Result.Fields[i].Name, err)
			}
		}
	}
	return m, nil
}

// canonicalizeMappingSource replaces a mapping's legacy expression dialect
// with its canonical structured source. A mapping authored with no expression
// and no source cannot be resolved and is rejected here.
func canonicalizeMappingSource(c *Binding, j int) error {
	mapping := &c.Mappings[j]
	if mapping.Source == nil {
		if strings.TrimSpace(mapping.Expression) == "" {
			return fmt.Errorf("binding %s -> %s: mapping target %q has no source expression", c.From, c.To, mapping.Target)
		}
		source, err := core.ParseMappingSource(c.From, mapping.Expression)
		if err != nil {
			return fmt.Errorf("binding %s -> %s: mapping target %q: %w", c.From, c.To, mapping.Target, err)
		}
		mapping.Source = &source
	}
	// Structured sources authored from another surface may still carry
	// camelCase keys; normalize every segment recursively to the canonical
	// snake_case the runtime exposes.
	if err := canonicalizeValueRef(mapping.Source); err != nil {
		return fmt.Errorf("binding %s -> %s: mapping target %q: %w", c.From, c.To, mapping.Target, err)
	}
	if err := mapping.Source.Validate(); err != nil {
		return fmt.Errorf("binding %s -> %s: mapping target %q: %w", c.From, c.To, mapping.Target, err)
	}
	mapping.Expression = ""
	return nil
}

const (
	canonicalValueRefMaxDepth = 64
	canonicalValueRefMaxNodes = 4096
)

// canonicalizeValueRef normalizes every node of a structured reference: path
// segments become canonical snake_case, and legacy literal containers are
// converted into recursive array/object references. The walk is bounded by the
// same depth/node budget the core validator enforces.
func canonicalizeValueRef(ref *core.ValueRef) error {
	if ref == nil {
		return nil
	}
	nodes := 0
	return canonicalizeValueRefNode(ref, 1, &nodes)
}

func canonicalizeValueRefNode(ref *core.ValueRef, depth int, nodes *int) error {
	if depth > canonicalValueRefMaxDepth {
		return fmt.Errorf("value ref depth %d exceeds maximum of %d", depth, canonicalValueRefMaxDepth)
	}
	*nodes++
	if *nodes > canonicalValueRefMaxNodes {
		return fmt.Errorf("value ref node count %d exceeds maximum of %d", *nodes, canonicalValueRefMaxNodes)
	}

	if len(ref.Path) > canonicalValueRefMaxDepth {
		return fmt.Errorf("value ref path has %d segments; maximum is %d", len(ref.Path), canonicalValueRefMaxDepth)
	}
	for i, segment := range ref.Path {
		ref.Path[i] = core.CamelToSnake(segment)
	}

	switch ref.Kind {
	case core.ValueRefArray:
		if len(ref.Items) > canonicalValueRefMaxNodes-*nodes {
			return fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		for i := range ref.Items {
			if err := canonicalizeValueRefNode(&ref.Items[i], depth+1, nodes); err != nil {
				return err
			}
		}
	case core.ValueRefObject:
		if len(ref.Fields) > canonicalValueRefMaxNodes-*nodes {
			return fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		keys := make([]string, 0, len(ref.Fields))
		for name := range ref.Fields {
			keys = append(keys, name)
		}
		sort.Strings(keys)
		for _, name := range keys {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("object reference field names must be non-empty")
			}
			fieldRef := ref.Fields[name]
			if err := canonicalizeValueRefNode(&fieldRef, depth+1, nodes); err != nil {
				return err
			}
			ref.Fields[name] = fieldRef
		}
	case core.ValueRefLiteral:
		if core.IsCompositeLiteralValue(ref.Value) {
			converted, err := valueRefFromLegacyContainer(ref.Value, depth, nodes)
			if err != nil {
				return err
			}
			*ref = converted
		}
	}
	return nil
}

// valueRefFromLegacyContainer converts a raw literal array/object into the
// canonical recursive reference kind. It exists only for the migration window:
// new authoring surfaces emit array/object references directly.
func valueRefFromLegacyContainer(value any, depth int, nodes *int) (core.ValueRef, error) {
	switch typed := value.(type) {
	case []any:
		if len(typed) > canonicalValueRefMaxNodes-*nodes {
			return core.ValueRef{}, fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		items := make([]core.ValueRef, len(typed))
		for i := range typed {
			ref, err := legacyLiteralNode(typed[i], depth+1, nodes)
			if err != nil {
				return core.ValueRef{}, err
			}
			items[i] = ref
		}
		return core.ValueRef{Kind: core.ValueRefArray, Items: items}, nil
	case map[string]any:
		if len(typed) > canonicalValueRefMaxNodes-*nodes {
			return core.ValueRef{}, fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		fields := make(map[string]core.ValueRef, len(typed))
		keys := make([]string, 0, len(typed))
		for name := range typed {
			keys = append(keys, name)
		}
		sort.Strings(keys)
		for _, name := range keys {
			if strings.TrimSpace(name) == "" {
				return core.ValueRef{}, fmt.Errorf("object reference field names must be non-empty")
			}
			ref, err := legacyLiteralNode(typed[name], depth+1, nodes)
			if err != nil {
				return core.ValueRef{}, err
			}
			fields[name] = ref
		}
		return core.ValueRef{Kind: core.ValueRefObject, Fields: fields}, nil
	case []core.ValueRef:
		if len(typed) > canonicalValueRefMaxNodes-*nodes {
			return core.ValueRef{}, fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		items := make([]core.ValueRef, len(typed))
		for i := range typed {
			items[i] = typed[i]
			if err := canonicalizeValueRefNode(&items[i], depth+1, nodes); err != nil {
				return core.ValueRef{}, err
			}
		}
		return core.ValueRef{Kind: core.ValueRefArray, Items: items}, nil
	case map[string]core.ValueRef:
		if len(typed) > canonicalValueRefMaxNodes-*nodes {
			return core.ValueRef{}, fmt.Errorf("value ref node count exceeds maximum of %d", canonicalValueRefMaxNodes)
		}
		fields := make(map[string]core.ValueRef, len(typed))
		keys := make([]string, 0, len(typed))
		for name := range typed {
			keys = append(keys, name)
		}
		sort.Strings(keys)
		for _, name := range keys {
			if strings.TrimSpace(name) == "" {
				return core.ValueRef{}, fmt.Errorf("object reference field names must be non-empty")
			}
			fieldRef := typed[name]
			if err := canonicalizeValueRefNode(&fieldRef, depth+1, nodes); err != nil {
				return core.ValueRef{}, err
			}
			fields[name] = fieldRef
		}
		return core.ValueRef{Kind: core.ValueRefObject, Fields: fields}, nil
	default:
		return core.ValueRef{}, fmt.Errorf("unsupported legacy literal container %T; use the array or object kind", value)
	}
}

func legacyLiteralNode(value any, depth int, nodes *int) (core.ValueRef, error) {
	if depth > canonicalValueRefMaxDepth {
		return core.ValueRef{}, fmt.Errorf("value ref depth %d exceeds maximum of %d", depth, canonicalValueRefMaxDepth)
	}
	*nodes++
	if *nodes > canonicalValueRefMaxNodes {
		return core.ValueRef{}, fmt.Errorf("value ref node count %d exceeds maximum of %d", *nodes, canonicalValueRefMaxNodes)
	}
	if core.IsCompositeLiteralValue(value) {
		return valueRefFromLegacyContainer(value, depth, nodes)
	}
	if ref, ok := value.(core.ValueRef); ok {
		if err := canonicalizeValueRefNode(&ref, depth, nodes); err != nil {
			return core.ValueRef{}, err
		}
		return ref, nil
	}
	return core.ValueRef{Kind: core.ValueRefLiteral, Value: value}, nil
}

// canonicalizeExpression rewrites camelCase identifier tokens to snake_case.
func canonicalizeExpression(expression string) string {
	runes := []rune(expression)
	b := make([]rune, 0, len(runes))
	i, n := 0, len(runes)
	for i < n {
		r := runes[i]
		switch {
		case r == '\'' || r == '"':
			quote := r
			b = append(b, quote)
			i++
			for i < n {
				cur := runes[i]
				b = append(b, cur)
				i++
				if cur == '\\' && i < n {
					b = append(b, runes[i])
					i++
					continue
				}
				if cur == quote {
					break
				}
			}
		case isIdentifierStart(r):
			start := i
			for i < n && isIdentifierChar(runes[i]) {
				i++
			}
			word := string(runes[start:i])
			if !strings.HasPrefix(word, "$") {
				if snake := core.CamelToSnake(word); snake != word {
					b = append(b, []rune(snake)...)
					continue
				}
			}
			b = append(b, runes[start:i]...)
		default:
			b = append(b, r)
			i++
		}
	}
	return string(b)
}

func isIdentifierStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func isIdentifierChar(r rune) bool {
	return isIdentifierStart(r) || unicode.IsDigit(r)
}
