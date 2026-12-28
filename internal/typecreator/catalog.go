package typecreator

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

// The Classic Mac OS Type/Creator catalog (18,984 entries), gzip-compressed.
//
//go:embed data/catalog.json.gz
var catalogGZ []byte

// CatalogMagic is a data-fork signature recorded for a catalog entry.
type CatalogMagic struct {
	Hex    string `json:"hex"`
	Offset int    `json:"offset"`
	Format string `json:"format,omitempty"`
}

// CatalogEntry is one Type/Creator record in the catalog.
type CatalogEntry struct {
	Type        string         `json:"type"`
	Creator     string         `json:"creator"`
	Extensions  []string       `json:"extensions"`
	Magic       []CatalogMagic `json:"magic"`
	Category    string         `json:"category"`
	Group       string         `json:"group"`
	App         string         `json:"app"`
	Publisher   string         `json:"publisher"`
	Description string         `json:"description"`
	Name        string         `json:"name"`
	Source      string         `json:"source"`
	Note        string         `json:"note,omitempty"`
	Flags       []string       `json:"flags,omitempty"`
}

type catalogFile struct {
	Database   string         `json:"database"`
	Generated  string         `json:"generated"`
	EntryCount int            `json:"entry_count"`
	Entries    []CatalogEntry `json:"entries"`
}

// Catalog is the loaded Type/Creator catalog.
type Catalog struct {
	Database  string
	Generated string
	Entries   []CatalogEntry
}

// LookupOptions filters a catalog lookup. All non-empty filters must match
// (logical AND).
type LookupOptions struct {
	Type       string // exact 4-character Type code
	Creator    string // exact 4-character Creator code
	Ext        string // extension, with or without a leading dot (case-insensitive)
	Group      string // case-insensitive substring of group or category
	Query      string // case-insensitive substring across type, creator, app, publisher, description, extensions
	IgnoreCase bool   // compare Type and Creator case-insensitively
	Limit      int    // maximum entries to return; 0 returns all
}

var (
	catalogOnce sync.Once
	catalog     *Catalog
	catalogErr  error
)

// LoadCatalog returns the embedded catalog, decompressing it on first use.
func LoadCatalog() (*Catalog, error) {
	catalogOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(catalogGZ))
		if err != nil {
			catalogErr = fmt.Errorf("embedded catalog: %w", err)
			return
		}
		defer zr.Close()
		raw, err := io.ReadAll(zr)
		if err != nil {
			catalogErr = fmt.Errorf("embedded catalog: %w", err)
			return
		}
		var cf catalogFile
		if err := json.Unmarshal(raw, &cf); err != nil {
			catalogErr = fmt.Errorf("embedded catalog: %w", err)
			return
		}
		if cf.EntryCount != 0 && cf.EntryCount != len(cf.Entries) {
			catalogErr = fmt.Errorf("embedded catalog: entry_count %d but %d entries", cf.EntryCount, len(cf.Entries))
			return
		}
		catalog = &Catalog{Database: cf.Database, Generated: cf.Generated, Entries: cf.Entries}
	})
	return catalog, catalogErr
}

// NormalizeExt lowercases an extension and adds a leading dot if missing.
func NormalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

func codeEqual(a, b string, ignoreCase bool) bool {
	if ignoreCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (e *CatalogEntry) matches(o LookupOptions, ext, group, query string) bool {
	if o.Type != "" && !codeEqual(e.Type, o.Type, o.IgnoreCase) {
		return false
	}
	if o.Creator != "" && !codeEqual(e.Creator, o.Creator, o.IgnoreCase) {
		return false
	}
	if ext != "" {
		found := false
		for _, x := range e.Extensions {
			if strings.ToLower(x) == ext {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if group != "" {
		if !strings.Contains(strings.ToLower(e.Group), group) && !strings.Contains(strings.ToLower(e.Category), group) {
			return false
		}
	}
	if query != "" {
		hit := strings.Contains(strings.ToLower(e.Type), query) ||
			strings.Contains(strings.ToLower(e.Creator), query) ||
			strings.Contains(strings.ToLower(e.App), query) ||
			strings.Contains(strings.ToLower(e.Publisher), query) ||
			strings.Contains(strings.ToLower(e.Description), query)
		if !hit {
			for _, x := range e.Extensions {
				if strings.Contains(strings.ToLower(x), query) {
					hit = true
					break
				}
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// Lookup returns catalog entries matching opts, plus the total number of
// matches before the limit is applied.
func Lookup(opts LookupOptions) ([]CatalogEntry, int, error) {
	c, err := LoadCatalog()
	if err != nil {
		return nil, 0, err
	}
	return c.Lookup(opts)
}

// Lookup returns catalog entries matching opts, plus the total number of
// matches before the limit is applied. A Limit of 0 returns every match.
func (c *Catalog) Lookup(opts LookupOptions) ([]CatalogEntry, int, error) {
	if opts.Limit < 0 {
		return nil, 0, fmt.Errorf("--limit must be 0 or more")
	}
	ext := NormalizeExt(opts.Ext)
	group := strings.ToLower(strings.TrimSpace(opts.Group))
	query := strings.ToLower(strings.TrimSpace(opts.Query))
	out := []CatalogEntry{}
	total := 0
	for i := range c.Entries {
		e := &c.Entries[i]
		if !e.matches(opts, ext, group, query) {
			continue
		}
		total++
		if opts.Limit == 0 || len(out) < opts.Limit {
			out = append(out, *e)
		}
	}
	return out, total, nil
}
