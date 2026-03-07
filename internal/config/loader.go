package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func Load(configDir string) (*Config, []ServerConfig, error) {
	cfg, err := loadMainConfig(configDir)
	if err != nil {
		return nil, nil, err
	}

	servers, err := loadServerConfigs(configDir)
	if err != nil {
		return nil, nil, err
	}
	servers = append(servers, cfg.Servers...)

	projections, err := loadProjectionConfigs(configDir)
	if err != nil {
		return nil, nil, err
	}
	mergeProjections(servers, projections)

	return cfg, servers, nil
}

// loadProjectionConfigs reads ~/.minimcp/projections/<server>.yaml files.
// Each file is map[tool-name]*ProjectionConfig.
func loadProjectionConfigs(dir string) (map[string]map[string]*ProjectionConfig, error) {
	pattern := filepath.Join(dir, "projections", "*.yaml")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}

	out := make(map[string]map[string]*ProjectionConfig)
	for _, p := range paths {
		serverName := filepath.Base(p[:len(p)-5]) // strip .yaml
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		var toolProjections map[string]*ProjectionConfig
		if err := yaml.Unmarshal(data, &toolProjections); err != nil {
			return nil, fmt.Errorf("parse %s: %w", p, err)
		}
		out[serverName] = toolProjections
	}
	return out, nil
}

// mergeProjections overlays projection dir configs onto server configs.
// Projection dir wins over inline server config projections.
func mergeProjections(servers []ServerConfig, projections map[string]map[string]*ProjectionConfig) {
	for i := range servers {
		toolProjections, ok := projections[servers[i].Name]
		if !ok {
			continue
		}
		if servers[i].Projections == nil {
			servers[i].Projections = make(map[string]*ProjectionConfig)
		}
		for tool, p := range toolProjections {
			servers[i].Projections[tool] = p
		}
	}
}

func loadMainConfig(dir string) (*Config, error) {
	cfg := DefaultConfig()
	path := filepath.Join(dir, "config.yaml")

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

func loadServerConfigs(dir string) ([]ServerConfig, error) {
	pattern := filepath.Join(dir, "servers", "*.yaml")
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, err
	}

	var servers []ServerConfig
	for _, p := range paths {
		s, err := loadServerConfig(p)
		if err != nil {
			return nil, err
		}
		servers = append(servers, *s)
	}
	return servers, nil
}

func loadServerConfig(path string) (*ServerConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var s ServerConfig
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &s, nil
}

func DefaultConfigDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".minimcp")
}
