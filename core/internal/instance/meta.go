package instance

import (
	"encoding/json"
	"minecraft-manager/internal/files"
	"minecraft-manager/internal/i18n"
	"os"
	"path/filepath"
)

type InstanceMeta struct {
	LoaderType     string   `json:"loader_type"`
	MCVersion      string   `json:"mc_version"`
	LoaderVersion  string   `json:"loader_version,omitempty"`
	RAMGB          int      `json:"ram_gb,omitempty"`
	MinRAMGB       int      `json:"min_ram_gb,omitempty"`
	LaunchArgs     []string `json:"launch_args,omitempty"`
	JavaPath       string   `json:"java_path,omitempty"`
	JavaMajor      int      `json:"java_major,omitempty"`
	TunnelProvider string   `json:"tunnel_provider,omitempty"`
	Domain         string   `json:"domain,omitempty"`
	TunnelAddress  string   `json:"tunnel_address,omitempty"`
	PlayitTunnel   string   `json:"playit_tunnel,omitempty"`
	OpenPort       bool     `json:"open_port,omitempty"`
	Modpack        *Modpack `json:"modpack,omitempty"`
}

// Modpack es del que salio la instancia
type Modpack struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Page    string `json:"page,omitempty"`
	Source  string `json:"source,omitempty"`
	Project string `json:"project,omitempty"`
	File    string `json:"file,omitempty"`
}

func SaveMeta(instanceDir string, meta InstanceMeta) error {
	path := filepath.Join(instanceDir, "instance.json")
	data, err := json.MarshalIndent(meta, "", "    ")
	if err != nil {
		return err
	}
	return files.Write(path, data)
}

func LoadMeta(instanceDir string) (*InstanceMeta, error) {
	path := filepath.Join(instanceDir, "instance.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, i18n.Errorf("no se encontró metadata de la instancia: %w", err)
	}
	var meta InstanceMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

type Installed struct {
	LoaderType    string
	MCVersion     string
	LoaderVersion string
	LaunchArgs    []string
	JavaPath      string
	JavaMajor     int
}

func (m *InstanceMeta) ApplyInstall(installed Installed) {
	m.LoaderType = installed.LoaderType
	m.MCVersion = installed.MCVersion
	m.LoaderVersion = installed.LoaderVersion
	m.LaunchArgs = installed.LaunchArgs
	m.JavaPath = installed.JavaPath
	m.JavaMajor = installed.JavaMajor
}
