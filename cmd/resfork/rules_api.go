package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

func (d *daemon) handleGetRules(w http.ResponseWriter, r *http.Request) {
	defaults, _ := typecreator.DefaultRules()
	var custom []typecreator.Rule
	if d.cfg.Rules != "" {
		loaded, err := typecreator.LoadRules(d.cfg.Rules)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			apiError(w, http.StatusInternalServerError, err)
			return
		}
		custom = loaded
	}
	if custom == nil {
		custom = []typecreator.Rule{}
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"rules_file":    d.cfg.Rules,
		"writable":      d.cfg.Rules != "" && !d.cfg.ReadOnly,
		"read_only":     d.cfg.ReadOnly,
		"builtin_count": len(defaults),
		"rules":         custom,
	})
}

func (d *daemon) handlePutRules(w http.ResponseWriter, r *http.Request) {
	if d.cfg.Rules == "" {
		apiError(w, http.StatusBadRequest, errors.New("no rules_file configured (set --rules or rules_file in config.yaml)"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		apiError(w, http.StatusBadRequest, fmt.Errorf("read body: %w", err))
		return
	}
	rules, err := typecreator.ParseRules(body, "rules")
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	// Normalize extensions so every non-empty extension starts with a dot.
	for i := range rules {
		var clean []string
		for _, e := range rules[i].Extensions {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			clean = append(clean, e)
		}
		rules[i].Extensions = clean
		if rules[i].Magic == "" && rules[i].MagicHex == "" && len(rules[i].Extensions) == 0 {
			apiError(w, http.StatusBadRequest, fmt.Errorf("rules: rule %d: needs magic, magic_hex, or extensions", i))
			return
		}
	}
	if rules == nil {
		rules = []typecreator.Rule{}
	}
	payload, err := json.MarshalIndent(typecreator.RuleSet{Rules: rules}, "", "  ")
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	payload = append(payload, '\n')

	d.opMu.Lock()
	defer d.opMu.Unlock()
	if err := writeFileAtomic(d.cfg.Rules, payload, 0o644); err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	d.reloadRules(rules)
	d.events.add("info", "rules", d.cfg.Rules, fmt.Sprintf("saved %d custom rule(s)", len(rules)))
	defaults, _ := typecreator.DefaultRules()
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"rules_file":    d.cfg.Rules,
		"builtin_count": len(defaults),
		"count":         len(rules),
		"rules":         rules,
	})
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".resfork-rules-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
