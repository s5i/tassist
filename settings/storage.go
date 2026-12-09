package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const (
	UpdaterModeAutomatic = "Automatic"
	UpdaterModeManual    = "Manual"
	UpdaterModeDisabled  = "Disabled"
)

type Storage struct {
	file   string
	preset *Preset
	stored StoredSettings
}

type StoredSettings struct {
	Preset                   string               `yaml:"preset"`
	UpdaterMode              string               `yaml:"updater_mode,omitempty"`
	SkipVersion              string               `yaml:"skip_version,omitempty"`
	ClientPaths              map[string]string    `yaml:"client_paths,omitempty"`
	CamPaths                 map[string]*CamPaths `yaml:"cam_paths,omitempty"`
	RunOnStartup             bool                 `yaml:"run_on_startup,omitempty"`
	OpenBrowserOnStartup     *bool                `yaml:"open_browser_on_startup,omitempty"`
	AutoUnpauseOnExpIncrease bool                 `yaml:"auto_unpause_on_exp_increase,omitempty"`
}

func New(dir string) (*Storage, error) {
	s := &Storage{
		file: filepath.Join(dir, "settings.yaml"),
	}

	data, err := os.ReadFile(s.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.stored = StoredSettings{Preset: Ancestra}
			s.preset = Presets[Ancestra]
			return s, nil
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, &s.stored); err != nil {
		return nil, err
	}

	p, ok := Presets[s.stored.Preset]
	if !ok {
		return nil, fmt.Errorf("unknown preset %q", s.stored.Preset)
	}
	s.preset = p

	return s, nil
}

func (s *Storage) Preset() *Preset {
	return s.preset
}

func (s *Storage) SwitchPreset(id string) error {
	p, ok := Presets[id]
	if !ok {
		return fmt.Errorf("unknown preset %q", id)
	}

	s.stored.Preset = id
	if err := s.save(); err != nil {
		return err
	}

	s.preset = p

	return nil
}

func (s *Storage) UpdaterMode() string {
	switch s.stored.UpdaterMode {
	case UpdaterModeAutomatic, UpdaterModeManual, UpdaterModeDisabled:
		return s.stored.UpdaterMode
	default:
		return UpdaterModeManual
	}
}

func (s *Storage) SkipVersion() string {
	return s.stored.SkipVersion
}

func (s *Storage) SetUpdaterMode(mode string) error {
	switch mode {
	case UpdaterModeAutomatic, UpdaterModeManual, UpdaterModeDisabled:
		s.stored.UpdaterMode = mode
		return s.save()
	default:
		return fmt.Errorf("unknown updater mode %q", mode)
	}
}

func (s *Storage) SetSkipVersion(v string) error {
	s.stored.SkipVersion = v
	return s.save()
}

func (s *Storage) ClientPath(world string) string {
	if s.stored.ClientPaths == nil {
		return ""
	}
	return s.stored.ClientPaths[world]
}

func (s *Storage) SetClientPath(world, path string) error {
	if s.stored.ClientPaths == nil {
		s.stored.ClientPaths = make(map[string]string)
	}
	if path == "" {
		delete(s.stored.ClientPaths, world)
	} else {
		s.stored.ClientPaths[world] = path
	}
	return s.save()
}

func (s *Storage) CamPaths(server string) CamPaths {
	if s.stored.CamPaths == nil {
		return CamPaths{}
	}
	p := s.stored.CamPaths[server]
	if p == nil {
		return CamPaths{}
	}
	return *p
}

func (s *Storage) SetCamPaths(server string, paths CamPaths) error {
	if s.stored.CamPaths == nil {
		s.stored.CamPaths = make(map[string]*CamPaths)
	}
	if paths.Dir == "" && paths.Dat == "" {
		delete(s.stored.CamPaths, server)
	} else {
		s.stored.CamPaths[server] = &CamPaths{Dir: paths.Dir, Dat: paths.Dat}
	}
	return s.save()
}

func (s *Storage) CfgPath() string {
	p := s.ClientPath(s.preset.World)
	if p == "" {
		return ""
	}
	return filepath.Join(p, "game", s.preset.CfgName)
}

func (s *Storage) RunOnStartup() bool {
	return s.stored.RunOnStartup
}

func (s *Storage) OpenBrowserOnStartup() bool {
	if s.stored.OpenBrowserOnStartup == nil {
		return false
	}
	return *s.stored.OpenBrowserOnStartup
}

func (s *Storage) SetStartupSettings(runOnStartup, openBrowserOnStartup bool) error {
	s.stored.RunOnStartup = runOnStartup
	v := openBrowserOnStartup
	s.stored.OpenBrowserOnStartup = &v
	return s.save()
}

func (s *Storage) AutoUnpauseOnExpIncrease() bool {
	return s.stored.AutoUnpauseOnExpIncrease
}

func (s *Storage) SetAutoUnpauseOnExpIncrease(v bool) error {
	s.stored.AutoUnpauseOnExpIncrease = v
	return s.save()
}

func (s *Storage) save() error {
	data, err := yaml.Marshal(&s.stored)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(s.file), 0755); err != nil {
		return err
	}

	return os.WriteFile(s.file, data, 0644)
}
