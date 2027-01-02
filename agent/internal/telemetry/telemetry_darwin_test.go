package telemetry

import (
	"os"
	"testing"
	"time"
)

func TestDarwinHost(t *testing.T) {
	a, ok := readCPUSample()
	time.Sleep(250 * time.Millisecond)
	b, ok2 := readCPUSample()
	total, used := readMemory()
	self, found := taskForPID(int32(os.Getpid()))
	if !ok || !ok2 || b.total <= a.total || used == 0 || used > total || !found || self.Resident == 0 || self.Threads < 1 || readHostUptimeSec() == 0 || readProcessCount() == 0 {
		t.Fatalf("bad sample: cpu=%v/%v mem=%d/%d self=%+v", a, b, used, total, self)
	}
}
