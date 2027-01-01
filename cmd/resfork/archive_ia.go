package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// Internet Archive connector: user-started search, item file listing and
// single-file download through the documented public APIs.

const (
	archiveSearchEndpoint   = "https://archive.org/advancedsearch.php"
	archiveMetadataEndpoint = "https://archive.org/metadata/"
	archiveDownloadEndpoint = "https://archive.org/download/"
	archiveDetailsEndpoint  = "https://archive.org/details/"
	archiveDefaultRows      = 25
	archiveMaxRows          = 100
	archiveMaxResults       = 10000
)

// flexString accepts JSON strings, numbers and booleans.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexString(s)
		return nil
	}
	*f = flexString(string(b))
	return nil
}

// flexStrings accepts a JSON string or an array of strings.
type flexStrings []string

func (f *flexStrings) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = nil
		return nil
	}
	if b[0] == '[' {
		var raw []flexString
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		out := make([]string, 0, len(raw))
		for _, s := range raw {
			out = append(out, string(s))
		}
		*f = out
		return nil
	}
	var s flexString
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*f = []string{string(s)}
	return nil
}

func truthy(s flexString) bool {
	switch strings.ToLower(strings.TrimSpace(string(s))) {
	case "true", "1", "yes":
		return true
	}
	return false
}

type archiveSearchOptions struct {
	Query    string
	Page     int
	Rows     int
	AllMedia bool
}

type archiveSearchHit struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title,omitempty"`
	Creator    string `json:"creator,omitempty"`
	Year       string `json:"year,omitempty"`
	MediaType  string `json:"mediatype,omitempty"`
	Downloads  int64  `json:"downloads,omitempty"`
	ItemURL    string `json:"item_url"`
}

type archiveSearchResult struct {
	OK        bool               `json:"ok"`
	Connector string             `json:"connector,omitempty"`
	Site      string             `json:"site"`
	SiteURL   string             `json:"site_url"`
	Query     string             `json:"query"`
	SearchURL string             `json:"search_url"`
	Page      int                `json:"page"`
	Rows      int                `json:"rows"`
	Total     int64              `json:"total"`
	AllMedia  bool               `json:"all_media"`
	Cached    bool               `json:"cached"`
	Partial   bool               `json:"partial,omitempty"`
	Results   []archiveSearchHit `json:"results"`
}

func validArchiveIdentifier(id string) bool {
	if id == "" || len(id) > 255 {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		ok := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '_' || b == '-' || b == '@'
		if !ok {
			return false
		}
	}
	return id != "." && id != ".."
}

func archiveItemURL(id string) string {
	return archiveDetailsEndpoint + url.PathEscape(id)
}

func lucenePhrase(q string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range q {
		if r == '"' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

func archiveSearch(ctx context.Context, rt *archiveRuntime, opts archiveSearchOptions) (archiveSearchResult, error) {
	q := strings.TrimSpace(opts.Query)
	if q == "" {
		return archiveSearchResult{}, fmt.Errorf("%w: search text is required", errArchiveBadInput)
	}
	if len(q) > 300 {
		return archiveSearchResult{}, fmt.Errorf("%w: search text is too long (300 characters max)", errArchiveBadInput)
	}
	for _, r := range q {
		if r < 0x20 || r == 0x7f {
			return archiveSearchResult{}, fmt.Errorf("%w: search text contains control characters", errArchiveBadInput)
		}
	}
	page, rows := opts.Page, opts.Rows
	if page == 0 {
		page = 1
	}
	if rows == 0 {
		rows = archiveDefaultRows
	}
	if page < 1 || rows < 1 || rows > archiveMaxRows {
		return archiveSearchResult{}, fmt.Errorf("%w: page must be 1 or more, and rows must be between 1 and %d", errArchiveBadInput, archiveMaxRows)
	}
	if page*rows > archiveMaxResults {
		return archiveSearchResult{}, fmt.Errorf("%w: Internet Archive search stops at %d results; narrow the search", errArchiveBadInput, archiveMaxResults)
	}
	full := lucenePhrase(q)
	if !opts.AllMedia {
		full += " AND mediatype:software"
	}
	v := url.Values{}
	v.Set("q", full)
	for _, f := range []string{"identifier", "title", "creator", "year", "mediatype", "downloads"} {
		v.Add("fl[]", f)
	}
	v.Set("rows", strconv.Itoa(rows))
	v.Set("page", strconv.Itoa(page))
	v.Set("output", "json")
	reqURL := archiveSearchEndpoint + "?" + v.Encode()
	res, err := rt.getJSON(ctx, reqURL, "search|"+v.Encode(), archiveSearchTTL)
	if err != nil {
		return archiveSearchResult{}, err
	}
	var parsed struct {
		Response struct {
			NumFound int64 `json:"numFound"`
			Docs     []struct {
				Identifier flexString  `json:"identifier"`
				Title      flexStrings `json:"title"`
				Creator    flexStrings `json:"creator"`
				Year       flexString  `json:"year"`
				MediaType  flexString  `json:"mediatype"`
				Downloads  flexString  `json:"downloads"`
			} `json:"docs"`
		} `json:"response"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		return archiveSearchResult{}, errors.New("Internet Archive search returned an unexpected response")
	}
	out := archiveSearchResult{
		OK: true, Site: "Internet Archive", SiteURL: "https://archive.org/",
		Query: q, Page: page, Rows: rows, Total: parsed.Response.NumFound, AllMedia: opts.AllMedia, Cached: res.Cached,
		SearchURL: "https://archive.org/search?query=" + url.QueryEscape(full),
		Results:   []archiveSearchHit{},
	}
	for _, d := range parsed.Response.Docs {
		id := string(d.Identifier)
		if !validArchiveIdentifier(id) {
			continue
		}
		dl, _ := strconv.ParseInt(string(d.Downloads), 10, 64)
		out.Results = append(out.Results, archiveSearchHit{
			Identifier: id,
			Title:      strings.Join(d.Title, ", "),
			Creator:    strings.Join(d.Creator, ", "),
			Year:       string(d.Year),
			MediaType:  string(d.MediaType),
			Downloads:  dl,
			ItemURL:    archiveItemURL(id),
		})
	}
	return out, nil
}

type iaMetadata struct {
	IsDark   flexString `json:"is_dark"`
	Metadata struct {
		Identifier           flexString  `json:"identifier"`
		Title                flexString  `json:"title"`
		Creator              flexStrings `json:"creator"`
		Uploader             flexString  `json:"uploader"`
		MediaType            flexString  `json:"mediatype"`
		Collection           flexStrings `json:"collection"`
		Year                 flexString  `json:"year"`
		LicenseURL           flexString  `json:"licenseurl"`
		AccessRestrictedItem flexString  `json:"access-restricted-item"`
		NoDownload           flexString  `json:"nodownload"`
		IsDark               flexString  `json:"is_dark"`
	} `json:"metadata"`
	Files []struct {
		Name    string     `json:"name"`
		Source  string     `json:"source"`
		Format  string     `json:"format"`
		Size    flexString `json:"size"`
		MD5     string     `json:"md5"`
		SHA1    string     `json:"sha1"`
		CRC32   string     `json:"crc32"`
		Private flexString `json:"private"`
	} `json:"files"`
}

type archiveItemFile struct {
	Name      string `json:"name"`
	IsDir     bool   `json:"is_dir,omitempty"`
	Size      int64  `json:"size"`
	Format    string `json:"format,omitempty"`
	Source    string `json:"source,omitempty"`
	MD5       string `json:"md5,omitempty"`
	SHA1      string `json:"sha1,omitempty"`
	Derived   bool   `json:"derived"`
	Available bool   `json:"available"`
	Status    string `json:"status"`
	URL       string `json:"download_url"`
}

type archiveItemResult struct {
	OK          bool              `json:"ok"`
	Connector   string            `json:"connector,omitempty"`
	Site        string            `json:"site"`
	SiteURL     string            `json:"site_url"`
	Identifier  string            `json:"identifier"`
	Title       string            `json:"title,omitempty"`
	Creator     string            `json:"creator,omitempty"`
	Uploader    string            `json:"uploader,omitempty"`
	MediaType   string            `json:"mediatype,omitempty"`
	Year        string            `json:"year,omitempty"`
	LicenseURL  string            `json:"license_url,omitempty"`
	ItemURL     string            `json:"item_url"`
	Access      string            `json:"access"`
	Note        string            `json:"note,omitempty"`
	ShowDerived bool              `json:"show_derived"`
	HiddenFiles int               `json:"hidden_files"`
	Cached      bool              `json:"cached"`
	Files       []archiveItemFile `json:"files"`

	dark       bool
	restricted bool
	nodownload bool
	collection bool
}

func isDerivedArchiveFile(source, format, name string) bool {
	if source == "derivative" || source == "metadata" {
		return true
	}
	base := path.Base(name)
	if strings.HasPrefix(base, "__ia_thumb") {
		return true
	}
	switch format {
	case "Metadata", "Archive BitTorrent", "Item Tile", "Thumbnail", "JPEG Thumb", "Item Image":
		return true
	}
	for _, suffix := range []string{"_files.xml", "_meta.xml", "_meta.sqlite", "_reviews.xml", "_archive.torrent"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func loadArchiveItem(ctx context.Context, rt *archiveRuntime, id string) (iaMetadata, bool, error) {
	if !validArchiveIdentifier(id) {
		return iaMetadata{}, false, fmt.Errorf("%w: invalid Internet Archive identifier", errArchiveBadInput)
	}
	res, err := rt.getJSON(ctx, archiveMetadataEndpoint+url.PathEscape(id), "item|"+id, archiveListingTTL)
	if err != nil {
		return iaMetadata{}, false, err
	}
	var m iaMetadata
	if err := json.Unmarshal(res.Body, &m); err != nil {
		return iaMetadata{}, false, errors.New("Internet Archive returned unexpected item metadata")
	}
	if string(m.Metadata.Identifier) == "" && len(m.Files) == 0 {
		return iaMetadata{}, res.Cached, errArchiveNotFound
	}
	return m, res.Cached, nil
}

func archiveItem(ctx context.Context, rt *archiveRuntime, id string, showDerived bool) (archiveItemResult, error) {
	m, cached, err := loadArchiveItem(ctx, rt, id)
	if err != nil {
		return archiveItemResult{}, err
	}
	out := archiveItemResult{
		OK: true, Site: "Internet Archive", SiteURL: "https://archive.org/",
		Identifier: id, Title: string(m.Metadata.Title), Creator: strings.Join(m.Metadata.Creator, ", "),
		Uploader: string(m.Metadata.Uploader), MediaType: string(m.Metadata.MediaType), Year: string(m.Metadata.Year),
		LicenseURL: string(m.Metadata.LicenseURL), ItemURL: archiveItemURL(id), ShowDerived: showDerived, Cached: cached,
		Files: []archiveItemFile{},
	}
	out.dark = truthy(m.IsDark) || truthy(m.Metadata.IsDark)
	out.restricted = truthy(m.Metadata.AccessRestrictedItem)
	out.nodownload = truthy(m.Metadata.NoDownload)
	out.collection = strings.EqualFold(string(m.Metadata.MediaType), "collection")
	for _, c := range m.Metadata.Collection {
		if strings.EqualFold(c, "nodownload") {
			out.nodownload = true
		}
	}
	signedIn := rt.settings.Creds != nil
	switch {
	case out.dark:
		out.Access = "dark"
		out.Note = "This item is dark on Internet Archive, which usually means it was removed. Its files can't be downloaded."
	case out.nodownload:
		out.Access = "nodownload"
		out.Note = "Internet Archive marks this item as not downloadable. You can still open its item page."
	case out.restricted:
		out.Access = "restricted"
		if signedIn {
			out.Note = "This item is access-restricted. ResFork will try your configured Internet Archive account, which may also need its login cookies."
		} else {
			out.Note = "This item is access-restricted. Configure your own Internet Archive keys to try downloading it, or open its item page."
		}
	case out.collection:
		out.Access = "collection"
		out.Note = "This is a collection, not a downloadable item."
	default:
		out.Access = "open"
	}
	for _, f := range m.Files {
		if f.Name == "" || hasDotDotSegment(f.Name) {
			continue
		}
		derived := isDerivedArchiveFile(f.Source, f.Format, f.Name)
		if derived && !showDerived {
			out.HiddenFiles++
			continue
		}
		size, _ := strconv.ParseInt(string(f.Size), 10, 64)
		file := archiveItemFile{
			Name: f.Name, Size: size, Format: f.Format, Source: f.Source, MD5: f.MD5, SHA1: f.SHA1, Derived: derived,
			Available: true, Status: "available", URL: archiveFileURL(id, f.Name),
		}
		private := truthy(f.Private)
		switch {
		case out.dark:
			file.Available, file.Status = false, "dark"
		case out.nodownload:
			file.Available, file.Status = false, "nodownload"
		case (out.restricted || private) && !signedIn:
			file.Available, file.Status = false, "restricted"
		case out.restricted || private:
			file.Status = "restricted"
		}
		out.Files = append(out.Files, file)
	}
	return out, nil
}

func archiveFileURL(id, name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return archiveDownloadEndpoint + url.PathEscape(id) + "/" + strings.Join(parts, "/")
}

type archiveDownloadOptions struct {
	Identifier string
	File       string
	Dir        string
	Filename   string
	Backend    string
	MaxBytes   int64
	Force      bool
	Anonymous  bool
}

type archiveDownloadResult struct {
	fetchResult
	Connector   string `json:"connector,omitempty"`
	Site        string `json:"site"`
	FolderFiles int    `json:"folder_files,omitempty"`
	FolderDirs  int    `json:"folder_dirs,omitempty"`
	IsFolder    bool   `json:"is_folder,omitempty"`
	Identifier string `json:"identifier"`
	File       string `json:"file"`
	ItemURL    string `json:"item_url"`
	MD5        string `json:"md5,omitempty"`
	SHA1       string `json:"sha1,omitempty"`
	Verified   bool   `json:"checksum_verified"`
	Access     string `json:"access"`
}

var errArchiveUnavailable = errors.New("file is not available for download")
var errArchiveChecksum = errors.New("downloaded file doesn't match the Internet Archive checksum")

func looksLikeHTML(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := io.ReadFull(f, buf)
	head := strings.ToLower(strings.TrimSpace(string(buf[:n])))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

func hashFile(p string) (string, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	m, s := md5.New(), sha1.New()
	if _, err := io.Copy(io.MultiWriter(m, s), f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(m.Sum(nil)), hex.EncodeToString(s.Sum(nil)), nil
}

func archiveDownload(ctx context.Context, rt *archiveRuntime, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	if err := rt.checkArchiveDownloadAllowed(); err != nil {
		return archiveDownloadResult{}, err
	}
	name := strings.TrimPrefix(opts.File, "/")
	if name == "" || hasDotDotSegment(name) || strings.Contains(name, "\\") {
		return archiveDownloadResult{}, fmt.Errorf("%w: invalid file name", errArchiveBadInput)
	}
	item, err := archiveItem(ctx, rt, opts.Identifier, true)
	if err != nil {
		return archiveDownloadResult{}, err
	}
	var found *archiveItemFile
	for i := range item.Files {
		if item.Files[i].Name == name {
			found = &item.Files[i]
			break
		}
	}
	if found == nil {
		return archiveDownloadResult{}, fmt.Errorf("%w: %q isn't listed in Internet Archive item %s; see %s", errArchiveNotFound, name, opts.Identifier, item.ItemURL)
	}
	switch {
	case item.dark:
		return archiveDownloadResult{}, fmt.Errorf("%w: this item is dark on Internet Archive, which usually means it was removed; see %s", errArchiveUnavailable, item.ItemURL)
	case item.nodownload:
		return archiveDownloadResult{}, fmt.Errorf("%w: Internet Archive marks this item as not downloadable; see %s", errArchiveUnavailable, item.ItemURL)
	}
	creds := rt.settings.Creds
	if opts.Anonymous {
		creds = nil
	}
	if !found.Available && creds == nil {
		return archiveDownloadResult{}, fmt.Errorf("%w: this file is access-restricted; configure your own Internet Archive keys, or see %s", errArchiveUnavailable, item.ItemURL)
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 << 20
	}
	if found.Size > maxBytes {
		return archiveDownloadResult{}, fmt.Errorf("%w: %s is %d bytes, over the %d byte limit", errFetchTooLarge, name, found.Size, maxBytes)
	}
	filename := opts.Filename
	if filename == "" {
		var ok bool
		filename, ok = cleanDerivedFilename(path.Base(name))
		if !ok {
			return archiveDownloadResult{}, fmt.Errorf("%w: can't make a safe file name from %q; pass a file name", errArchiveBadInput, name)
		}
	}
	dlURL := archiveFileURL(opts.Identifier, name)
	wantMD5, wantSHA1 := strings.ToLower(found.MD5), strings.ToLower(found.SHA1)
	lower := strings.ToLower(name)
	isHTMLName := strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")
	var gotMD5, gotSHA1 string
	verified := false
	res, err := downloadURL(ctx, fetchOptions{
		URL:          dlURL,
		Dir:          opts.Dir,
		Filename:     filename,
		MaxBytes:     maxBytes,
		AllowPrivate: rt.settings.AllowPrivate,
		Force:        opts.Force,
		ArchiveAuth:  creds,
		UserAgent:    archiveUserAgent(),
		CheckRedirect: func(u *url.URL) error {
			if !archiveAuthAllowed(u) {
				return fmt.Errorf("Internet Archive redirected the download to a host ResFork doesn't allow; see %s", item.ItemURL)
			}
			return nil
		},
		StatusError: rt.noteDownloadStatus,
		CheckResponse: func(resp *http.Response, tmp string) error {
			ct := resp.Header.Get("Content-Type")
			if mt, _, perr := mime.ParseMediaType(ct); perr == nil {
				ct = mt
			}
			if !isHTMLName && (strings.EqualFold(ct, "text/html") || strings.EqualFold(ct, "application/xhtml+xml") || looksLikeHTML(tmp)) {
				return fmt.Errorf("Internet Archive returned a web page instead of the file, which can mean a login or error page; see %s", item.ItemURL)
			}
			m, s, herr := hashFile(tmp)
			if herr != nil {
				return herr
			}
			gotMD5, gotSHA1 = m, s
			if wantMD5 != "" && m != wantMD5 {
				return fmt.Errorf("%w (MD5)", errArchiveChecksum)
			}
			if wantSHA1 != "" && s != wantSHA1 {
				return fmt.Errorf("%w (SHA-1)", errArchiveChecksum)
			}
			verified = wantMD5 != "" || wantSHA1 != ""
			return nil
		},
	})
	if err != nil {
		return archiveDownloadResult{}, creds.redactError(err)
	}
	return archiveDownloadResult{
		fetchResult: res, Site: "Internet Archive", Identifier: opts.Identifier, File: name,
		ItemURL: item.ItemURL, MD5: gotMD5, SHA1: gotSHA1, Verified: verified, Access: item.Access,
	}, nil
}


type internetArchiveConnector struct{}

func init() {
	registerConnector(internetArchiveConnector{})
}

func (internetArchiveConnector) connectorID() string   { return connectorInternetArchive }
func (internetArchiveConnector) connectorName() string { return "Internet Archive" }
func (internetArchiveConnector) siteURL() string       { return "https://archive.org/" }
func (internetArchiveConnector) enabledIn(cfg serverConfig) bool {
	return cfg.ArchiveInternetArchiveEnabled
}
func (internetArchiveConnector) caps() connectorCaps {
	return connectorCaps{
		Search:           true,
		Browse:           false,
		SupportsAllMedia: true,
		SupportsDerived:  true,
		SupportsAuth:     true,
	}
}
func (internetArchiveConnector) minSpacing() time.Duration { return archiveMinSpacing }
func (internetArchiveConnector) search(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveSearchOptions) (archiveSearchResult, error) {
	res, err := archiveSearch(ctx, rt, opts)
	res.Connector = connectorInternetArchive
	return res, err
}
func (internetArchiveConnector) item(ctx context.Context, rt *archiveRuntime, cfg serverConfig, id string, showDerived bool) (archiveItemResult, error) {
	res, err := archiveItem(ctx, rt, id, showDerived)
	res.Connector = connectorInternetArchive
	return res, err
}
func (internetArchiveConnector) download(ctx context.Context, rt *archiveRuntime, cfg serverConfig, opts archiveDownloadOptions) (archiveDownloadResult, error) {
	res, err := archiveDownload(ctx, rt, opts)
	res.Connector = connectorInternetArchive
	return res, err
}
