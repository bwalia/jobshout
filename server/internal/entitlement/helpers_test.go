package entitlement

import (
	"encoding/json"
	"strings"
)

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
func contains(s, sub string) bool       { return strings.Contains(s, sub) }
