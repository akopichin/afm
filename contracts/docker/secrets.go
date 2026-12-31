package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm/contracts/config"
	"github.com/akopichin/afm/contracts/secrets"
)

// best-effort, для раскрытия ~ на хосте
func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// ResolveSystemPrompt читает "file:PATH"; пустая ссылка даёт ("", nil).
func ResolveSystemPrompt(ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if !strings.HasPrefix(ref, "file:") {
		return "", fmt.Errorf("system_prompt must be file:PATH, got %q", ref)
	}
	path := secrets.ExpandHome(strings.TrimPrefix(ref, "file:"), homeDir())
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("system_prompt not found: %s: %w", path, err)
	}
	return string(data), nil
}

// LoadSecretLayers: слои по умолчанию или файл override; только на хосте.
func LoadSecretLayers(override, projectDir string) (map[string]string, error) {
	var files []string
	if override != "" {
		files = []string{override}
	} else {
		files = []string{
			filepath.Join(homeDir(), config.AfmDir, "secrets.env"),
			filepath.Join(projectDir, config.AfmDir, "secrets.env"),
		}
	}
	return secrets.LoadSecrets(files)
}
