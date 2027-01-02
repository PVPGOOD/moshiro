package telemetry

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// rusage_info_v2 from sys/resource.h.
type usageV2 struct {
	UUID        [16]byte
	Counters    [16]uint64
	Read, Write uint64
}

var pidUsage func(int32, int32, *usageV2) int32

func init() { samplePlatform = sampleMac; commandLine = macCommand }

func macCommand(pid int32) string {
	b, err := unix.SysctlRaw("kern.procargs2", int(pid))
	if err != nil || len(b) < 5 {
		return ""
	}
	n := int(binary.LittleEndian.Uint32(b))
	path, args, ok := bytes.Cut(b[4:], []byte{0})
	if !ok || n < 1 || n > 4096 {
		return ""
	}
	argv := bytes.SplitN(bytes.TrimLeft(args, "\x00"), []byte{0}, n+1)
	if len(argv) < n {
		return ""
	}
	names := make([]string, 0, n-1)
	for _, arg := range argv[1:n] {
		names = append(names, string(arg))
	}
	return commandSummary(filepath.Base(string(path)), names)
}

var diskField = regexp.MustCompile(`"(Operations|Bytes) \((Read|Write)\)"=([0-9]+)`)

func macDisk(out string) rawDiskStat {
	d := rawDiskStat{at: time.Now()}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"Statistics" =`) {
			continue
		}
		fields := diskField.FindAllStringSubmatch(line, -1)
		if len(fields) != 4 {
			continue
		}
		for _, v := range fields {
			n, err := strconv.ParseUint(v[3], 10, 64)
			if err != nil {
				return rawDiskStat{}
			}
			switch v[1] + v[2] {
			case "OperationsRead":
				d.reads += n
			case "OperationsWrite":
				d.writes += n
			case "BytesRead":
				d.readSec += n / 512
			case "BytesWrite":
				d.writeSec += n / 512
			}
		}
		d.valid = true
	}
	return d
}

var macMHz = regexp.MustCompile(`(?i)CPU [^\n]*active frequency:\s*([0-9.]+) MHz`)
var macTemp = regexp.MustCompile(`CPU die temperature:\s*([0-9.]+) C`)

func sampleMac(ctx context.Context, freq bool) platformData {
	var p platformData
	p.Pressure, _ = unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if b, e := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rc", "IOBlockStorageDriver", "-d1", "-w0").Output(); e == nil {
		p.disk = macDisk(string(b))
	}
	if b, e := exec.CommandContext(ctx, "/usr/sbin/netstat", "-an", "-p", "tcp").Output(); e == nil {
		n := uint64(strings.Count(string(b), "ESTABLISHED"))
		p.TCP = &n
	}
	if os.Geteuid() == 0 {
		samplers := "smc"
		if freq {
			samplers = "cpu_power,smc"
		}
		run := func(s string) ([]byte, error) {
			return exec.CommandContext(ctx, "/usr/bin/powermetrics", "-n", "1", "-i", "200", "--samplers", s).Output()
		}
		b, e := run(samplers)
		if e != nil && freq {
			b, e = run("cpu_power")
		}
		if e == nil {
			if m := macTemp.FindSubmatch(b); m != nil {
				v, _ := strconv.ParseFloat(string(m[1]), 64)
				p.Temp = &v
			}
			if m := macMHz.FindSubmatch(b); m != nil {
				p.MHz, _ = strconv.ParseFloat(string(m[1]), 64)
			}
		}
	}
	return p
}
