package main

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

const (
	lookupDefaultLimit = 50
	lookupMaxLimit     = 500
)

// handleLookup serves GET /api/lookup, searching the embedded Type/Creator
// catalog. Query params: q (alias query), type, creator, ext, group,
// ignore_case (1/true), limit (default 50, capped at 500; 0 means the cap).
func (d *daemon) handleLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		apiError(w, http.StatusMethodNotAllowed, errors.New("method not allowed; use GET"))
		return
	}
	q := r.URL.Query()
	query := q.Get("q")
	if strings.TrimSpace(query) == "" {
		query = q.Get("query")
	}
	limit := lookupDefaultLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			apiError(w, http.StatusBadRequest, fmt.Errorf("invalid limit %q: must be a whole number 0 or more", raw))
			return
		}
		limit = n
	}
	if limit == 0 || limit > lookupMaxLimit {
		limit = lookupMaxLimit
	}
	ignoreCase := false
	if raw := strings.TrimSpace(q.Get("ignore_case")); raw != "" {
		b, err := parseBool(raw)
		if err != nil {
			apiError(w, http.StatusBadRequest, fmt.Errorf("invalid ignore_case %q", raw))
			return
		}
		ignoreCase = b
	}
	entries, total, err := typecreator.Lookup(typecreator.LookupOptions{
		Type:       q.Get("type"),
		Creator:    q.Get("creator"),
		Ext:        q.Get("ext"),
		Group:      q.Get("group"),
		Query:      query,
		IgnoreCase: ignoreCase,
		Limit:      limit,
	})
	if err != nil {
		apiError(w, http.StatusInternalServerError, err)
		return
	}
	if entries == nil {
		entries = []typecreator.CatalogEntry{}
	}
	writeAPIJSON(w, http.StatusOK, lookupJSON{TotalMatches: total, Returned: len(entries), Entries: entries})
}
