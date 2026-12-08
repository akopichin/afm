package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/akopichin/afm/contracts/config"
)

// accountingDisplay resolves for the read-only CLI commands whether cost/usage display is on (AFM_ACCOUNTING wins)
// and whether money is shown. They must work without a usable config: a load error is reported, defaults apply.
func accountingDisplay() (enabled, showMoney bool) {
	home, _ := os.UserHomeDir() // "" on error → the global layer just isn't found
	cfg, err := loadProductConfig(filepath.Join(home, config.AfmDir), fmDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: config not loaded, accounting display uses the defaults: %v\n", err)
	}
	return cfg.Accounting.IsEnabled(), cfg.Accounting.ShowMoneyEnabled()
}
