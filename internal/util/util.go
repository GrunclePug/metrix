package util

import (
	"fmt"
	"strconv"
	"strings"
)

// Evaluate compares a result value against a rule target using the provided operator.
// It supports numeric comparisons (>, <, >=, <=) and string/existence checks (==, !=, contains, empty).
func Evaluate(resultVal interface{}, operator string, target string) bool {
	// Convert the result value to a string for baseline comparison
	var valStr string
	if resultVal == nil {
		valStr = ""
	} else {
		valStr = fmt.Sprintf("%v", resultVal)
		if valStr == "<nil>" {
			valStr = ""
		}
	}

	switch operator {
	case "==":
		if isTrueStr(valStr) && isTrueStr(target) {
			return true
		}
		if isFalseStr(valStr) && isFalseStr(target) {
			return true
		}
		return valStr == target
	case "!=":
		if isTrueStr(valStr) && isTrueStr(target) {
			return false
		}
		if isFalseStr(valStr) && isFalseStr(target) {
			return false
		}
		return valStr != target
	case "contains":
		return strings.Contains(valStr, target)
	case "empty":
		return valStr == ""
	case ">", "<", ">=", "<=":
		return compareNumeric(valStr, operator, target)
	default:
		return false
	}
}

func isTrueStr(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes" || s == "on"
}

func isFalseStr(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "false" || s == "0" || s == "no" || s == "off"
}

// compareNumeric handles the float64 parsing and comparison logic.
func compareNumeric(valStr, operator, target string) bool {
	v, errV := strconv.ParseFloat(valStr, 64)
	t, errT := strconv.ParseFloat(target, 64)

	// If either isn't a valid number, we can't do numeric comparison.
	if errV != nil || errT != nil {
		return false
	}

	switch operator {
	case ">":
		return v > t
	case "<":
		return v < t
	case ">=":
		return v >= t
	case "<=":
		return v <= t
	}
	return false
}

// Slugify lowercases s and reduces it to a URL-safe slug of [a-z0-9-].
func Slugify(s string) string {
	s = strings.ToLower(s)
	res := make([]rune, 0, len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			res = append(res, r)
		} else if r == ' ' || r == '-' || r == '_' {
			res = append(res, '-')
		}
	}
	return strings.Trim(string(res), "-")
}
