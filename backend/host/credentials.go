package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// credential is an endpoint and the key to use it. Credentials are configured
// on the server only, by editing credentials.json in the data directory, and
// assemblies refer to them by name. The file is read on every use, so edits
// take effect without a restart.
//
//	{"anthropic-main": {"base_url": "https://...", "api_key": "sk-..."}}
type credential struct {
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	// Direct has agents reach the endpoint without the HTTP(S) proxy the
	// service's environment names, for an endpoint the proxy is not for.
	Direct bool `json:"direct,omitempty"`
}

// loadCredentials reads the credentials file; a missing file means none.
func loadCredentials(path string) (map[string]credential, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]credential{}, nil
	}
	if err != nil {
		return nil, err
	}
	creds := map[string]credential{}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&creds); err != nil {
		return nil, fmt.Errorf("credentials: %w", err)
	}
	return creds, nil
}
