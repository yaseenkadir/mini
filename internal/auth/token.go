package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/oauth2"

	"github.com/minimcp/minimcp/internal/config"
)

func Load(configDir, serverName string) (*oauth2.Token, error) {
	if !config.ValidServerName.MatchString(serverName) {
		return nil, fmt.Errorf("invalid server name: %q", serverName)
	}
	data, err := os.ReadFile(tokenPath(configDir, serverName))
	if err != nil {
		return nil, err
	}
	var t oauth2.Token
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

func Save(configDir, serverName string, t *oauth2.Token) error {
	if !config.ValidServerName.MatchString(serverName) {
		return fmt.Errorf("invalid server name: %q", serverName)
	}
	dir := filepath.Join(configDir, "tokens")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(tokenPath(configDir, serverName), data, 0600)
}

func IsNotFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

func tokenPath(configDir, serverName string) string {
	return filepath.Join(configDir, "tokens", serverName+".json")
}
