package manifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// ErrUnsupportedRule identifies a port schema rule outside the canonical
// subset. ValidatePortRules wraps it with the rule name and path so callers
// can distinguish an unsupported rule from a malformed rule value.
var ErrUnsupportedRule = errors.New("unsupported schema rule")

// maxRuleDepth bounds recursive properties/items traversal. Canonical
// manifests are JSON, but a programmatically built rule map may be cyclic;
// the bound keeps validation finite in that case.
const maxRuleDepth = 64

// ValidatePortRules checks a canonical port's schema rules against the one
// allowlist shared by every authoring surface. Supported rules are the basic
// scalar and collection constraints, nested object properties, enum, nullable,
// and array-item rules (recursively). Unknown keys and malformed values are
// rejected here so an unsupported rule can never be silently dropped by
// compilation. Rules are optional: a port with no rules is always valid.
func ValidatePortRules(p Port) error {
	if len(p.Rules) == 0 {
		return nil
	}
	return validateRuleSet(p.Rules, "rules", 0)
}

// validateRuleSet walks one rule object. Keys are visited in sorted order so
// the same manifest always produces the same error, regardless of Go map
// iteration order.
func validateRuleSet(rules map[string]any, path string, depth int) error {
	if depth > maxRuleDepth {
		return fmt.Errorf("%s: schema rules exceed maximum nesting depth of %d", path, maxRuleDepth)
	}

	for _, key := range sortedRuleKeys(rules) {
		rulePath := path + "." + key
		value := rules[key]
		switch key {
		case "type", "format", "pattern":
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%s: expected string", rulePath)
			}
		case "required", "uniqueItems", "nullable":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s: expected boolean", rulePath)
			}
		case "minLength", "maxLength", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf", "minItems", "maxItems":
			if !isRuleNumber(value) {
				return fmt.Errorf("%s: expected number", rulePath)
			}
		case "enum":
			if _, ok := value.([]any); !ok {
				return fmt.Errorf("%s: expected array", rulePath)
			}
		case "properties":
			properties, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: expected object", rulePath)
			}
			for _, name := range sortedRuleKeys(properties) {
				child, ok := properties[name].(map[string]any)
				if !ok {
					return fmt.Errorf("%s.%s: expected object", rulePath, name)
				}
				if err := validateRuleSet(child, rulePath+"."+name, depth+1); err != nil {
					return err
				}
			}
		case "items":
			child, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("%s: expected object", rulePath)
			}
			if err := validateRuleSet(child, rulePath, depth+1); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w %q at %s", ErrUnsupportedRule, key, path)
		}
	}
	return nil
}

func sortedRuleKeys(rules map[string]any) []string {
	keys := make([]string, 0, len(rules))
	for key := range rules {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// isRuleNumber accepts the numeric representations a canonical JSON manifest
// can produce as well as values built directly in Go.
func isRuleNumber(value any) bool {
	switch value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return true
	default:
		return false
	}
}
