package main

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// Helpers for HTTPS mirror connectors.
func sameHTTPSHost(base *url.URL) func(*url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	return func(u *url.URL) bool {
		return u != nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), base.Hostname()) && port(u) == port(base)
	}
}

func cleanMirrorRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.TrimPrefix(p, "./")
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	if strings.Contains(p, "\\") || hasDotDotSegment(p) {
		return "", fmt.Errorf("%w: invalid path %q", errArchiveBadInput, p)
	}
	return p, nil
}

func joinMirrorURL(base *url.URL, rel string, isDir bool) string {
	u := *base
	if rel != "" {
		// Keep Path decoded; URL.String escapes it once. Escaping here as well
		// would turn a space into %2520.
		u.Path = strings.TrimRight(base.Path, "/") + "/" + rel
		u.RawPath = ""
		if isDir {
			u.Path += "/"
		}
	}
	return u.String()
}

// Link text may contain markup, such as <strong> around folder names on mirrors.apple2.org.za.
var htmlHrefRe = regexp.MustCompile("(?is)<a\\s+[^>]*href=[\"']([^\"']+)[\"'][^>]*>(.*?)</a>")

func parseHTMLDirectoryListing(body []byte, baseDir string) []archiveItemFile {
	matches := htmlHrefRe.FindAllSubmatch(body, -1)
	seen := map[string]bool{}
	var dirs, files []archiveItemFile
	for _, m := range matches {
		href := strings.TrimSpace(html.UnescapeString(string(m[1])))
		if href == "" || strings.HasPrefix(href, "?") || strings.HasPrefix(href, "#") ||
			strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") ||
			strings.HasPrefix(href, "mailto:") || strings.HasPrefix(href, "/") {
			continue
		}
		if href == "./" || href == "../" || href == "." || href == ".." {
			continue
		}
		isDir := strings.HasSuffix(href, "/")
		rawName := strings.TrimSuffix(href, "/")
		if unesc, err := url.PathUnescape(rawName); err == nil {
			rawName = unesc
		}
		if rawName == "" || strings.HasPrefix(rawName, ".") || strings.HasPrefix(rawName, ":") ||
			strings.Contains(rawName, "/") || strings.Contains(rawName, "\\") {
			continue
		}
		if seen[rawName] {
			continue
		}
		seen[rawName] = true
		rel := rawName
		if baseDir != "" {
			rel = baseDir + "/" + rawName
		}
		entry := archiveItemFile{
			Name:      rel,
			IsDir:     isDir,
			Available: !isDir,
			Status:    "available",
		}
		if isDir {
			entry.Status = "folder"
			dirs = append(dirs, entry)
		} else {
			files = append(files, entry)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name < dirs[j].Name })
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return append(dirs, files...)
}
