package core

import (
	"errors"
	"fmt"
	"strings"
)

type ResourceType string
type ValueType string

// ValueBool is the one canonical spelling for the boolean value type. Authoring
// surfaces, manifests, builtins and runtime validation all use this spelling;
// "bool" is not an alias.
const (
	ValueAny    ValueType = "any"
	ValueString ValueType = "string"
	ValueNumber ValueType = "number"
	ValueBool   ValueType = "boolean"
	ValueObject ValueType = "object"
	ValueArray  ValueType = "array"
)

// ErrUnknownValueType identifies a port type outside the canonical set. The
// error from ParseValueType names the received spelling and the accepted types
// so a manifest can be repaired at the boundary that produced it.
var ErrUnknownValueType = errors.New("unknown value type")

// ParseValueType is the single conversion from an authored type spelling into
// a canonical core.ValueType. It rejects aliases and typos instead of casting
// arbitrary strings, which would let a port compile into a type no runtime
// value can satisfy.
func ParseValueType(raw string) (ValueType, error) {
	switch ValueType(raw) {
	case ValueAny, ValueString, ValueNumber, ValueBool, ValueObject, ValueArray:
		return ValueType(raw), nil
	case "bool":
		return "", fmt.Errorf("%w %q: boolean ports must use %q", ErrUnknownValueType, raw, ValueBool)
	default:
		return "", fmt.Errorf("%w %q: accepted value types are %s", ErrUnknownValueType, raw, strings.Join([]string{
			string(ValueAny), string(ValueString), string(ValueNumber), string(ValueBool), string(ValueObject), string(ValueArray),
		}, ", "))
	}
}

// Port is a typed parameter or result slot in the runtime contract. Required
// controls presence; Nullable controls whether a present null is accepted.
// The two states are independent: a nullable required port still rejects an
// omitted key, and an optional non-nullable port still rejects a present null.
type Port struct {
	Name     string
	Type     ValueType
	Required bool
	Nullable bool
}

type Endpoint struct {
	CapabilityID ID
	Port         string
}
