package docker

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/akopichin/afm/contracts/config"
)

// манифест file roots, передаваемый хостом в контейнер
const FileRootsEnvVar = "AFM_DOCKER_FILE_ROOTS"

const fileRootManifestVersion = 1

// один корень file browser: проект или browse:true extra_mount
type FileRootManifestEntry struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	ContainerPath string `json:"container_path"`
	MountReadOnly bool   `json:"mount_read_only"`
	Kind          string `json:"kind"` // "project" | "extra"
}

// версионированный список корней
type FileRootManifest struct {
	Version int                     `json:"version"`
	Roots   []FileRootManifestEntry `json:"roots"`
}

// приватные mount-пути не передаются
func BuildFileRootManifest(projectContainerPath string, mounts config.ExtraMounts) (FileRootManifest, error) {
	m := FileRootManifest{
		Version: fileRootManifestVersion,
		Roots: []FileRootManifestEntry{{
			ID:            "project",
			Label:         filepath.Base(projectContainerPath),
			ContainerPath: projectContainerPath,
			MountReadOnly: false,
			Kind:          "project",
		}},
	}

	seen := map[string]bool{projectContainerPath: true}
	n := 0
	for _, em := range mounts {
		if !em.Browse {
			continue
		}
		container := containerPathFor(projectContainerPath, em.Path)
		label := em.Name
		if label == "" {
			label = filepath.Base(container)
		}
		if seen[container] && label == filepath.Base(container) {
			continue
		}
		seen[container] = true
		n++
		m.Roots = append(m.Roots, FileRootManifestEntry{
			ID:            fmt.Sprintf("extra-%d", n),
			Label:         label,
			ContainerPath: container,
			MountReadOnly: true,
			Kind:          "extra",
		})
	}
	return m, nil
}

// тот же ResolveMountPath, что и ReExec, чтобы пути совпадали
func containerPathFor(projectContainerPath, path string) string {
	return ResolveMountPath(projectContainerPath, path, containerHome)
}

// EncodeFileRootManifest: JSON в base64 URL без padding, для env.
func EncodeFileRootManifest(m FileRootManifest) (string, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// DecodeFileRootManifest проверяет версию, уникальность id и абсолютность container_path.
func DecodeFileRootManifest(raw string) (FileRootManifest, error) {
	var m FileRootManifest
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return m, fmt.Errorf("decode file roots: %w", err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("parse file roots: %w", err)
	}
	if m.Version != fileRootManifestVersion {
		return m, fmt.Errorf("unsupported file roots version %d", m.Version)
	}
	ids := map[string]bool{}
	for _, r := range m.Roots {
		if ids[r.ID] {
			return m, fmt.Errorf("duplicate root id %q", r.ID)
		}
		ids[r.ID] = true
		if !filepath.IsAbs(r.ContainerPath) {
			return m, fmt.Errorf("root %q: container path not absolute: %q", r.ID, r.ContainerPath)
		}
	}
	return m, nil
}
