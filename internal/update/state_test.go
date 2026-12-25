package update

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.2", "v0.1.1", 1},
		{"0.2.0", "v0.1.9", 1},
		{"v0.1.2", "v0.1.2", 0},
		{"v0.1.1", "v0.1.2", -1},
		{"v0.1.2", "dev", 0},
		{"dev", "v0.1.2", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAdvisoryNeedsUpdate(t *testing.T) {
	adv := Advisory{TargetVersion: "v0.2.0"}
	if !adv.NeedsUpdate("v0.1.2") {
		t.Fatal("expected v0.1.2 to need update to v0.2.0")
	}
	if adv.NeedsUpdate("v0.2.0") {
		t.Fatal("expected v0.2.0 not to need update to v0.2.0")
	}
	if adv.NeedsUpdate("dev") {
		t.Fatal("expected dev not to trigger automatic update")
	}
}

func TestCanTransition(t *testing.T) {
	if !CanTransition(StateHealthy, StateAvailable) {
		t.Fatal("expected healthy -> available to be valid")
	}
	if !CanTransition(StateDownloading, StatePending) {
		t.Fatal("expected downloading -> pending to be valid")
	}
	if !CanTransition(StateDownloading, StateApplying) {
		t.Fatal("expected downloading -> applying to be valid")
	}
	if !CanTransition(StateAvailable, StateApplying) {
		t.Fatal("expected available -> applying to be valid")
	}
	if !CanTransition(StateApplying, StateCancelled) {
		t.Fatal("expected applying -> cancelled to be valid")
	}
	if CanTransition(StateDownloading, StateHealthy) {
		t.Fatal("expected downloading -> healthy to be invalid")
	}
	if !StateDownloading.IsActive() || !StateApplying.IsActive() || !StateRollingBack.IsActive() {
		t.Fatal("expected active states to report IsActive() == true")
	}
	if StateAvailable.IsActive() || !StateSucceeded.IsTerminal() || !StateFailed.IsTerminal() {
		t.Fatal("unexpected IsActive/IsTerminal classification")
	}
}
