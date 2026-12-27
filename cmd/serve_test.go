package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestPrintBannerSponsorLink(t *testing.T) {
	for _, show := range []bool{true, false} {
		var out bytes.Buffer
		printBanner(&out, show)
		if got := strings.Contains(out.String(), sponsorURL); got != show {
			t.Errorf("showSponsors=%v: banner contains sponsor link = %v", show, got)
		}
		if !strings.HasSuffix(out.String(), "\n\n") {
			t.Errorf("showSponsors=%v: banner does not end with a blank line", show)
		}
	}
}

func TestDisableSponsorsFlagIsBound(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("disable-sponsors")
	t.Cleanup(func() {
		flag.Value.Set("false")
		flag.Changed = false
	})
	if viper.GetBool("disable_sponsors") {
		t.Fatal("sponsor link is disabled by default")
	}
	if err := rootCmd.PersistentFlags().Set("disable-sponsors", "true"); err != nil {
		t.Fatal(err)
	}
	if !viper.GetBool("disable_sponsors") {
		t.Fatal("--disable-sponsors does not set disable_sponsors")
	}
}
