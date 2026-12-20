package template

import (
	"errors"
	"fmt"
	"html/template"
	"math/big"
	"reflect"
	"strings"
)

// comparisonFuncs replace Go's template comparisons, which fail when a whole number meets a decimal or a value is missing.
var comparisonFuncs = template.FuncMap{
	"eq": equalsAny,
	"ne": func(a, b any) (bool, error) {
		equal, err := equalsAny(a, b)
		return !equal, err
	},
	"lt": ordered(func(order int) bool { return order < 0 }),
	"le": ordered(func(order int) bool { return order <= 0 }),
	"gt": ordered(func(order int) bool { return order > 0 }),
	"ge": ordered(func(order int) bool { return order >= 0 }),
}

// equalsAny reports whether the first value equals any of the others.
func equalsAny(first any, others ...any) (bool, error) {
	if len(others) == 0 {
		return false, errors.New("missing argument for comparison")
	}
	for _, other := range others {
		equal, err := equals(first, other)
		if err != nil || equal {
			return equal, err
		}
	}
	return false, nil
}

// equals compares numbers by value and text by content, and rejects values of different types.
func equals(a, b any) (bool, error) {
	if a == nil || b == nil {
		return a == b, nil
	}
	if x, y := toNumber(a), toNumber(b); x != nil && y != nil {
		return x.Cmp(y) == 0, nil
	}
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	if x.Kind() == reflect.String && y.Kind() == reflect.String {
		return x.String() == y.String(), nil
	}
	if x.Type() != y.Type() || !x.Comparable() || !y.Comparable() {
		return false, fmt.Errorf("cannot compare %T with %T", a, b)
	}
	return a == b, nil
}

// ordered builds a comparison of two numbers or two texts that is false when either value is missing.
func ordered(matches func(order int) bool) func(a, b any) (bool, error) {
	return func(a, b any) (bool, error) {
		if a == nil || b == nil {
			return false, nil
		}
		if x, y := toNumber(a), toNumber(b); x != nil && y != nil {
			return matches(x.Cmp(y)), nil
		}
		x, y := reflect.ValueOf(a), reflect.ValueOf(b)
		if x.Kind() == reflect.String && y.Kind() == reflect.String {
			return matches(strings.Compare(x.String(), y.String())), nil
		}
		return false, fmt.Errorf("cannot compare %T with %T", a, b)
	}
}

// toNumber converts any integer or decimal without losing digits, and returns nil for other values.
func toNumber(value any) *big.Float {
	v := reflect.ValueOf(value)
	switch {
	case v.CanInt():
		return new(big.Float).SetInt64(v.Int())
	case v.CanUint():
		return new(big.Float).SetUint64(v.Uint())
	case v.CanFloat():
		return new(big.Float).SetFloat64(v.Float())
	}
	return nil
}
