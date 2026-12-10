package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/config"
)

// displayConfig is the configuration of the read-only CLI commands. They must work without a usable config: a load
// error is reported and the defaults apply.
func displayConfig() config.Config {
	home, _ := os.UserHomeDir() // "" on error → the global layer just isn't found
	cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: config not loaded, accounting display uses the defaults: %v\n", err)
	}
	return cfg
}

// accountingDisplay resolves for the read-only CLI commands whether cost/usage display is on (AFM_ACCOUNTING wins)
// and whether money is shown.
func accountingDisplay() (enabled, showMoney bool) {
	cfg := displayConfig()
	return cfg.Accounting.IsEnabled(), cfg.Accounting.ShowMoneyEnabled()
}
