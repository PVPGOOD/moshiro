//go:build windows

package telemetry

import (
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

func readVirtType() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\BIOS`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	model, _, _ := k.GetStringValue("SystemProductName")
	vendor, _, _ := k.GetStringValue("SystemManufacturer")
	hardware := strings.ToLower(vendor + " " + model)
	for _, pair := range [][2]string{{"vmware", "vmware"}, {"virtualbox", "virtualbox"}, {"virtual machine", "hyperv"}, {"kvm", "kvm"}, {"qemu", "kvm"}, {"xen", "xen"}, {"parallels", "vm"}, {"virtual", "vm"}} {
		if strings.Contains(hardware, pair[0]) {
			return pair[1]
		}
	}
	return ""
}
func readCPUStaticInfo() (string, float64) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return "", 0
	}
	defer k.Close()
	model, _, _ := k.GetStringValue("ProcessorNameString")
	mhz, _, _ := k.GetIntegerValue("~MHz")
	return strings.TrimSpace(model), float64(mhz)
}
func readPSI() (cpuS10, memS10, memF10, ioS10, ioF10 float64) { return 0, 0, 0, 0, 0 }
func readSwapInfo() (total, used uint64)                      { return 0, 0 }
func readVMStat() rawVMStat                                   { return rawVMStat{at: time.Now()} }
func resolveRootBlockDev() string                             { return "" }
func readDiskStats(string) rawDiskStat                        { return rawDiskStat{at: time.Now()} }
