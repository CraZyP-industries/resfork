package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

type lookupJSON struct {
	TotalMatches int                        `json:"total_matches"`
	Returned     int                        `json:"returned"`
	Entries      []typecreator.CatalogEntry `json:"entries"`
}

// ---------- lookup ----------

func cmdLookup(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("lookup", stderr)
	typ := fs.String("type", "", "exact 4-character Type code")
	creator := fs.String("creator", "", "exact 4-character Creator code")
	ext := fs.String("ext", "", "extension (with or without leading dot, case-insensitive)")
	group := fs.String("group", "", "group or category substring (case-insensitive)")
	fs.StringVar(group, "category", "", "alias for --group")
	query := fs.String("query", "", "substring across type, creator, app, publisher, description, extensions")
	ignoreCase := fs.Bool("ignore-case", false, "compare --type and --creator case-insensitively")
	limit := fs.Int("limit", 25, "maximum entries to show (0 for all)")
	asJSON := fs.Bool("json", false, "output JSON")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		p := strings.Join(pos, " ")
		if *query == "" {
			*query = p
		} else {
			*query = *query + " " + p
		}
	}
	if *typ == "" && *creator == "" && *ext == "" && *group == "" && *query == "" {
		return errors.New("lookup needs --type, --creator, --ext, --group, --query, or a search word")
	}
	if *limit < 0 {
		return errors.New("--limit must be 0 or more")
	}
	entries, total, err := typecreator.Lookup(typecreator.LookupOptions{
		Type:       *typ,
		Creator:    *creator,
		Ext:        *ext,
		Group:      *group,
		Query:      *query,
		IgnoreCase: *ignoreCase,
		Limit:      *limit,
	})
	if err != nil {
		return err
	}
	if entries == nil {
		entries = []typecreator.CatalogEntry{}
	}
	if *asJSON {
		return writeJSON(stdout, lookupJSON{TotalMatches: total, Returned: len(entries), Entries: entries})
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TYPE\tCREATOR\tEXT\tAPP\tDESCRIPTION\tGROUP")
	for _, e := range entries {
		exts := strings.Join(e.Extensions, ",")
		if exts == "" {
			exts = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			quoteCode(e.Type), quoteCode(e.Creator), exts, dash(e.App), dash(e.Description), dash(e.Group))
	}
	tw.Flush()
	if total > len(entries) {
		fmt.Fprintf(stdout, "%d of %d matches shown (use --limit 0 for all)\n", len(entries), total)
	} else {
		fmt.Fprintf(stdout, "%d match%s\n", total, plural(total))
	}
	return nil
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "es"
}
