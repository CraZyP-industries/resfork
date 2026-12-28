package typecreator

import (
	"bytes"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// The verified default rule set: 384 rules (21 magic, 363 extension) covering
// 376 extensions. See the README for sources.
//
//go:embed data/rules.json
var defaultRulesJSON []byte

var (
	defaultOnce  sync.Once
	defaultRules []Rule
	defaultErr   error
)

// parseRules decodes and validates rules in the --rules format
// ({"rules": [...]} or a bare array).
func parseRules(b []byte, label string) ([]Rule, error) {
	var rs RuleSet
	trim := bytes.TrimSpace(b)
	if len(trim) > 0 && trim[0] == '[' {
		if err := json.Unmarshal(trim, &rs.Rules); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
	} else if err := json.Unmarshal(trim, &rs); err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	for i, r := range rs.Rules {
		if len(r.Type) != 4 || len(r.Creator) != 4 {
			return nil, fmt.Errorf("%s: rule %d: type and creator must be exactly 4 characters", label, i)
		}
		if r.Magic == "" && r.MagicHex == "" && len(r.Extensions) == 0 {
			return nil, fmt.Errorf("%s: rule %d: needs magic, magic_hex, or extensions", label, i)
		}
		if r.Offset < 0 {
			return nil, fmt.Errorf("%s: rule %d: negative offset", label, i)
		}
		if r.MagicHex != "" {
			if _, err := hex.DecodeString(strings.ReplaceAll(r.MagicHex, " ", "")); err != nil {
				return nil, fmt.Errorf("%s: rule %d: bad magic_hex: %w", label, i, err)
			}
		}
	}
	return rs.Rules, nil
}

// DefaultRules returns the embedded default rules (384 verified rules).
// The returned slice is shared; callers must not modify it.
func DefaultRules() ([]Rule, error) {
	defaultOnce.Do(func() {
		defaultRules, defaultErr = parseRules(defaultRulesJSON, "embedded rules.json")
	})
	return defaultRules, defaultErr
}

// ParseRules decodes and validates rules in the --rules JSON format
// ({"rules": [...]} or a bare array).
func ParseRules(b []byte, label string) ([]Rule, error) {
	return parseRules(b, label)
}
