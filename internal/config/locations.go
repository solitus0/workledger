package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"gopkg.in/yaml.v3"
)

func ConfigPath() (string, error) {
	if value := os.Getenv("WORKLEDGER_CONFIG"); value != "" {
		return ExpandHome(value)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		if runtime.GOOS == "darwin" {
			base = filepath.Join(home, "Library", "Application Support")
		} else {
			base, err = os.UserConfigDir()
			if err != nil {
				return "", err
			}
		}
	}
	path := filepath.Join(base, "workledger", "config.yaml")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && os.Getenv("XDG_CONFIG_HOME") == "" {
		legacy := filepath.Join(home, ".config", "workledger", "config.yaml")
		if _, legacyErr := os.Stat(legacy); legacyErr == nil {
			return legacy, nil
		}
	}
	return path, nil
}

func defaultLedgerPath() (string, error) {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return filepath.Join(base, "workledger", "worklogs.db"), nil
	}
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			var err error
			base, err = os.UserConfigDir()
			if err != nil {
				return "", err
			}
		}
		return filepath.Join(base, "workledger", "worklogs.db"), nil
	case "darwin":
		home, err := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", "workledger", "worklogs.db"), err
	default:
		home, err := os.UserHomeDir()
		return filepath.Join(home, ".local", "state", "workledger", "worklogs.db"), err
	}
}

func readEffectiveFiles(userPath string) ([]byte, map[string]string, error) {
	values := map[string]any{}
	origins := map[string]string{}
	system := os.Getenv("WORKLEDGER_SYSTEM_CONFIG")
	if system == "" && runtime.GOOS != "windows" {
		system = "/etc/workledger/config.yaml"
	}
	project := os.Getenv("WORKLEDGER_PROJECT_CONFIG")
	if project == "" {
		project = "workledger.yaml"
	}
	for _, path := range []string{system, userPath, project} {
		if path == "" {
			continue
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		layer := map[string]any{}
		if err := yaml.Unmarshal(data, &layer); err != nil {
			return nil, nil, ValidationErrors{Issues: []ValidationIssue{{Field: path, Message: err.Error()}}}
		}
		mergeSettings(values, layer, origins, "", path)
	}
	for _, override := range []struct{ field, variable string }{
		{"default_output", "WORKLEDGER_OUTPUT"}, {"local_timezone", "WORKLEDGER_TIMEZONE"},
	} {
		if value, ok := os.LookupEnv(override.variable); ok {
			values[override.field] = value
			origins[override.field] = override.variable
		}
	}
	if path, ok := os.LookupEnv("WORKLEDGER_SQLITE_PATH"); ok {
		mergeSettings(values, map[string]any{"storage": map[string]any{"sqlite_path": path}}, origins, "", "WORKLEDGER_SQLITE_PATH")
	}
	data, err := yaml.Marshal(values)
	return data, origins, err
}

func mergeSettings(values, layer map[string]any, origins map[string]string, prefix, source string) {
	for key, value := range layer {
		if nested, ok := value.(map[string]any); ok {
			base, ok := values[key].(map[string]any)
			if !ok {
				base = map[string]any{}
				values[key] = base
			}
			mergeSettings(base, nested, origins, prefix+key+".", source)
		} else {
			values[key] = value
			if prefix == "" || prefix == "storage." || prefix == "worklogs." {
				origins[prefix+key] = source
			}
		}
	}
}

func ConfiguredOutput() string {
	path, err := ConfigPath()
	if err != nil {
		return ""
	}
	data, _, err := readEffectiveFiles(path)
	if err != nil {
		return ""
	}
	var config struct {
		Output string `yaml:"default_output"`
	}
	if yaml.Unmarshal(data, &config) != nil {
		return ""
	}
	return config.Output
}

func WriteInitial(path string) (bool, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	file, err := os.CreateTemp(dir, ".config-*.yaml")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(DefaultConfigBytes(nil))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return false, err
	}
	if err := os.Link(file.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("publish initial config: %w", err)
	}
	return true, nil
}
