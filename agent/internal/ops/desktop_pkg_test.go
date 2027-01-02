package ops

import (
	"context"
	"testing"
)

func TestDesktopUpgradeGuards(t *testing.T) {
	for _, pm := range []string{"brew", "winget"} {
		for _, req := range []PkgUpgradeRequest{{}, {Packages: []string{"--all"}}, {Packages: []string{"outside"}}, {SecurityOnly: true, Packages: []string{"allowed"}}} {
			dry := false
			req.DryRun = &dry
			res := UpgradePackagesDirect(context.Background(), pm, req, []string{"allowed"})
			if res.OK || res.Error == "" {
				t.Fatal(res)
			}
		}
	}
}

func TestWingetTable(t *testing.T) {
	u := wingetUpdates("Name Id Version Available Source\r\n-----------\r\nExample App Example.App 1.0 2.0 winget\r\n1 upgrades available.")
	if len(u) != 1 || u[0].Name != "Example.App" || u[0].To != "2.0" {
		t.Fatal(u)
	}
}
