package telemetry

import "testing"

func TestMacDiskCounters(t *testing.T) {
	const line = `"Statistics" = {"Bytes (Read)"=1024,"Operations (Read)"=5,"Bytes (Write)"=512,"Operations (Write)"=1}`
	d := macDisk(line + "\n" + line)
	if !d.valid || d.readSec != 4 || d.writeSec != 2 || d.reads != 10 || d.writes != 2 {
		t.Fatal(d)
	}
	if macDisk(`"Statistics" = {}`).valid {
		t.Fatal("incomplete sample")
	}
}
