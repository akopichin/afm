package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/config"
)

// The read-only CLI commands must work without a usable config: a load error is reported, defaults apply.
func displayConfig() config.Config {
	home, _ := os.UserHomeDir() // "" on error → the global layer just isn't found
	cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: config not loaded, accounting display uses the defaults: %v\n", err)
	}
	return cfg
}

// AFM_ACCOUNTING wins over the config.
func accountingDisplay() (enabled, showMoney bool) {
	cfg := displayConfig()
	return cfg.Accounting.IsEnabled(), cfg.Accounting.ShowMoneyEnabled()
}
