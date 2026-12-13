package utils

import (
	"fmt"
	"log/slog"
	"strconv"
)

func NumberToString(n interface{}) string {
	switch v := n.(type) {
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', 2, 64)
	case nil:
		return ""
	default:
		slog.Error("[API] Unhandled type", "type", v, "n", n)
		return fmt.Sprintf("%v", v)
	}
}

func ErrStringOrEmpty(e error) string {
	if e != nil {
		return e.Error()
	}

	return ""
}
