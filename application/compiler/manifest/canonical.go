package manifest

import (
	"fmt"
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
			for k, segment := range source.Path {
				source.Path[k] = core.CamelToSnake(segment)
			}
			// If the source already has a Kind, validate it structurally.
			if source.Kind != "" {
				if err := core.ValidateValueRef(*source, nil, 0, 0); err != nil {
					return nil, fmt.Errorf("result field %q source: %w", m.Result.Fields[i].Name, err)
				}
			} else if source.Capability != "" && len(source.Path) > 0 {
				// Legacy: no Kind set but capability + path present; canonicalize
				// the expression into a structured ValueRef.
				ref, err := core.ParseMappingSource(source.Capability, "source.result."+strings.Join(source.Path, "."))
				if err == nil {
					m.Result.Fields[i].Source = &ref
				}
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
	// camelCase keys; normalize every segment to the canonical snake_case the
	// runtime exposes.
	for k, segment := range mapping.Source.Path {
		mapping.Source.Path[k] = core.CamelToSnake(segment)
	}
	if err := mapping.Source.Validate(); err != nil {
		return fmt.Errorf("binding %s -> %s: mapping target %q: %w", c.From, c.To, mapping.Target, err)
	}
	mapping.Expression = ""
	return nil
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