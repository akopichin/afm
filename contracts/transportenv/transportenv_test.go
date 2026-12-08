package transportenv_test

import (
	"slices"
	"testing"

	"github.com/akopichin/afm/contracts/transportenv"
)

func TestStripDropsEveryTransportVariable(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"AFM_SECRET_CLAUDE=token",
		"AFM_SYSPROMPT_CLAUDE=prompt",
		"AFM_HOOK_SECRET_0_1=hook",
		"AFM_BROWSER_TOKEN=browser",
		"AFM_STAGE_ID=keeps",
		"HOME=/home/u",
	}
	want := []string{"PATH=/usr/bin", "AFM_STAGE_ID=keeps", "HOME=/home/u"}

	if got := transportenv.Strip(env); !slices.Equal(got, want) {
		t.Errorf("Strip = %v, want %v", got, want)
	}
	if len(env) != 7 || env[1] != "AFM_SECRET_CLAUDE=token" {
		t.Errorf("Strip changed its argument: %v", env)
	}
}
