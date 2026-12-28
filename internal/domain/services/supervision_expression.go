package services

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"runfoundry/internal/domain/entity"
)

// ErrContextUnavailable marks a condition that reads a field the current
// situation does not provide; the supervisor then pauses instead of
// guessing.
var ErrContextUnavailable = errors.New("condition context value unavailable")

// EvalContext holds the values a condition may read, keyed by field name.
// Values are string, float64, bool or []string.
type EvalContext map[string]any

// maxEvaluationSteps bounds the work of one evaluation, on top of the
// validated size limits.
const maxEvaluationSteps = 4 * maxExpressionNodes

// EvaluateExpression evaluates a validated condition. It never runs code:
// only the allowlisted operators exist. A missing field fails with
// ErrContextUnavailable, except for exists.
func EvaluateExpression(e entity.Expression, values EvalContext) (bool, error) {
	budget := maxEvaluationSteps
	return evaluate(e, values, 1, &budget)
}

func evaluate(e entity.Expression, values EvalContext, depth int, budget *int) (bool, error) {
	*budget--
	if *budget < 0 || depth > maxExpressionDepth {
		return false, fmt.Errorf("%w: condition too complex", entity.ErrInvalidPolicy)
	}
	switch {
	case e.All != nil:
		for _, child := range e.All {
			ok, err := evaluate(child, values, depth+1, budget)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case e.Any != nil:
		var unavailable error
		for _, child := range e.Any {
			ok, err := evaluate(child, values, depth+1, budget)
			if err != nil {
				if !errors.Is(err, ErrContextUnavailable) {
					return false, err
				}
				unavailable = err
				continue
			}
			if ok {
				return true, nil
			}
		}
		// No branch held; one that could not be read might have.
		return false, unavailable
	case e.Not != nil:
		ok, err := evaluate(*e.Not, values, depth+1, budget)
		return !ok, err
	}
	return compare(e, values)
}

func compare(e entity.Expression, values EvalContext) (bool, error) {
	if _, _, known := lookupField(e.Field); !known {
		return false, fmt.Errorf("%w: unknown field %q", entity.ErrInvalidPolicy, e.Field)
	}
	want, err := decodeValue(e.Value)
	if err != nil {
		return false, fmt.Errorf("%w: %v", entity.ErrInvalidPolicy, err)
	}
	got, present := values[e.Field]
	if e.Operator == "exists" {
		expect := true
		if b, ok := want.(bool); ok {
			expect = b
		}
		return present == expect, nil
	}
	if !present {
		return false, fmt.Errorf("%w: %s", ErrContextUnavailable, e.Field)
	}
	switch e.Operator {
	case "eq":
		return equalValues(got, want), nil
	case "ne":
		return !equalValues(got, want), nil
	case "gt", "gte", "lt", "lte":
		a, ok1 := got.(float64)
		b, ok2 := want.(float64)
		if !ok1 || !ok2 {
			return false, typeError(e)
		}
		switch e.Operator {
		case "gt":
			return a > b, nil
		case "gte":
			return a >= b, nil
		case "lt":
			return a < b, nil
		}
		return a <= b, nil
	case "contains":
		needle, ok := want.(string)
		if !ok {
			return false, typeError(e)
		}
		switch g := got.(type) {
		case string:
			return strings.Contains(g, needle), nil
		case []string:
			return slices.Contains(g, needle), nil
		}
		return false, typeError(e)
	case "startsWith", "endsWith":
		g, ok1 := got.(string)
		w, ok2 := want.(string)
		if !ok1 || !ok2 {
			return false, typeError(e)
		}
		if e.Operator == "startsWith" {
			return strings.HasPrefix(g, w), nil
		}
		return strings.HasSuffix(g, w), nil
	case "in":
		list, ok := want.([]any)
		if !ok {
			return false, typeError(e)
		}
		for _, item := range list {
			if equalValues(got, item) {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("%w: unknown operator %q", entity.ErrInvalidPolicy, e.Operator)
}

func typeError(e entity.Expression) error {
	return fmt.Errorf("%w: %s cannot compare %s", entity.ErrInvalidPolicy, e.Operator, e.Field)
}

func equalValues(a, b any) bool {
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case int:
		y, ok := b.(float64)
		return ok && float64(x) == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	}
	return false
}
