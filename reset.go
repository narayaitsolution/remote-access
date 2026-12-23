package main

import "errors"

// ResetSettings re-creates config.toml with the default settings. The saved
// servers and the added AI providers are kept (known_hosts is a separate file
// and is not touched). The app restarts afterwards to apply the defaults.
func (a *App) ResetSettings() error {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	// An unreadable config.toml means the servers in it are not loaded:
	// writing a new file now would lose them.
	if a.cfgErr != "" {
		return errors.New(L("config.toml tidak bisa dibaca, jadi tidak diubah supaya daftar server tidak hilang. Perbaiki file itu dulu.",
			"config.toml could not be read, so it is left unchanged to keep the server list. Fix the file first."))
	}
	cfg := defaultConfig()
	cfg.Profiles, cfg.AIProviders = a.cfg.Profiles, a.cfg.AIProviders
	cfg.Desktop = a.cfg.Desktop // access to this computer must not silently change
	// Not a preference: the first-run environment check need not show again.
	cfg.Settings.SetupDone = a.cfg.Settings.SetupDone
	if err := saveConfig(a.cfgPath, cfg); err != nil {
		return err
	}
	a.cfg = cfg
	return nil
}
