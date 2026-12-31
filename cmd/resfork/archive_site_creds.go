package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

type siteLoginCred struct {
	Login    string `json:"login,omitempty"`
	Password string `json:"password,omitempty"`
}

type hotlineCreds struct {
	Servers map[string]siteLoginCred `json:"servers,omitempty"`
}

type siteCredentialsFile struct {
	Hotline hotlineCreds             `json:"hotline,omitempty"`
	Sites   map[string]siteLoginCred `json:"sites,omitempty"`
}

func loadSiteCredentials(path string, roots []string) (*siteCredentialsFile, error) {
	if strings.TrimSpace(path) == "" {
		return &siteCredentialsFile{}, nil
	}
	for _, r := range roots {
		if r == "" {
			continue
		}
		if err := checkArchivePathOutside(path, r); err != nil {
			return nil, errors.New("archive_site_credentials_file must be outside the share root and watch directories")
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading archive_site_credentials_file: %w", err)
	}
	if st.Size() > 1<<20 {
		return nil, errors.New("archive_site_credentials_file is too large")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading archive_site_credentials_file: %w", err)
	}
	var sc siteCredentialsFile
	if err := json.Unmarshal(data, &sc); err != nil {
		return nil, fmt.Errorf("parsing archive_site_credentials_file: %w", err)
	}
	return &sc, nil
}
