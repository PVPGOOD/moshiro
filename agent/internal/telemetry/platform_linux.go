package telemetry

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func init() { samplePlatform = sampleLinux }

func sampleLinux(ctx context.Context, _ bool) platformData {
	p := platformData{psi: readable("/proc/pressure/cpu") && readable("/proc/pressure/io") && readable("/proc/pressure/memory")}
	var n uint64
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			p.TCP = nil
			break
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			if ctx.Err() != nil {
				f.Close()
				p.TCP = nil
				return p
			}
			fields := strings.Fields(s.Text())
			if len(fields) > 3 && fields[3] == "01" {
				n++
			}
		}
		f.Close()
		if s.Err() != nil {
			p.TCP = nil
			break
		}
		p.TCP = &n
	}
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range dirs {
		b, _ := os.ReadFile(d + "/name")
		switch strings.TrimSpace(string(b)) {
		case "coretemp", "k10temp", "zenpower":
			b, _ = os.ReadFile(d + "/temp1_input")
			v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
			if err == nil && v > 0 {
				v = round1(v / 1000)
				p.Temp = &v
				return p
			}
		}
	}
	return p
}
