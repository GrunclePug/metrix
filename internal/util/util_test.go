package util

import (
	"testing"
)

func TestEvaluate_BooleanNormalization(t *testing.T) {
	tests := []struct {
		val      interface{}
		op       string
		target   string
		expected bool
	}{
		// Boolean comparison (equal)
		{true, "==", "1", true},
		{true, "==", "true", true},
		{true, "==", "yes", true},
		{true, "==", "on", true},
		{false, "==", "0", true},
		{false, "==", "false", true},
		{false, "==", "no", true},
		{false, "==", "off", true},

		// Boolean comparison (not equal)
		{true, "==", "0", false},
		{true, "==", "false", false},
		{false, "==", "1", false},
		{false, "==", "true", false},

		// != Operator
		{true, "!=", "0", true},
		{true, "!=", "false", true},
		{true, "!=", "1", false},
		{true, "!=", "true", false},
		{false, "!=", "1", true},
		{false, "!=", "true", true},
		{false, "!=", "0", false},
		{false, "!=", "false", false},

		// Standard numeric comparison
		{10, ">", "5", true},
		{10, "<", "5", false},
		{10, ">=", "10", true},
		{10, "<=", "9", false},

		// Standard string comparison
		{"healthy", "==", "healthy", true},
		{"degraded", "!=", "healthy", true},
		{"offline", "contains", "line", true},
		{"", "empty", "", true},
		{nil, "empty", "", true},
		{nil, "==", "", true},
		{"", "==", "", true},
		{nil, "!=", "", false},
		{"", "!=", "", false},
		{"", "==", "something", false},
		{nil, "==", "something", false},
		{"something", "!=", "", true},
		{nil, "!=", "something", true},
	}

	for _, tc := range tests {
		result := Evaluate(tc.val, tc.op, tc.target)
		if result != tc.expected {
			t.Errorf("Evaluate(%v, %q, %q) = %t; expected %t", tc.val, tc.op, tc.target, result, tc.expected)
		}
	}
}
