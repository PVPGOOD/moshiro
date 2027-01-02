//go:build windows

package telemetry

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	modPsapi                 = windows.NewLazySystemDLL("psapi.dll")
	modIphlpapi              = windows.NewLazySystemDLL("iphlpapi.dll")
	modPowrprof              = windows.NewLazySystemDLL("powrprof.dll")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64       = modKernel32.NewProc("GetTickCount64")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")
	procGetProcessIoCounters = modKernel32.NewProc("GetProcessIoCounters")
	procGetIfTable2          = modIphlpapi.NewProc("GetIfTable2")
	procFreeMibTable         = modIphlpapi.NewProc("FreeMibTable")
	procCallNtPowerInfo      = modPowrprof.NewProc("CallNtPowerInformation")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type mibIfRow2 struct {
	InterfaceLuid               uint64
	InterfaceIndex              uint32
	InterfaceGuid               windows.GUID
	Alias                       [257]uint16
	Description                 [257]uint16
	PhysicalAddressLength       uint32
	PhysicalAddress             [32]byte
	PermanentPhysicalAddress    [32]byte
	Mtu                         uint32
	Type                        uint32
	TunnelType                  uint32
	MediaType                   uint32
	PhysicalMediumType          uint32
	AccessType                  uint32
	DirectionType               uint32
	InterfaceAndOperStatusFlags byte
	_                           [3]byte
	OperStatus                  uint32
	AdminStatus                 uint32
	MediaConnectState           uint32
	NetworkGuid                 windows.GUID
	ConnectionType              uint32
	_                           uint32
	TransmitLinkSpeed           uint64
	ReceiveLinkSpeed            uint64
	InOctets                    uint64
	InUcastPkts                 uint64
	InNUcastPkts                uint64
	InDiscards                  uint64
	InErrors                    uint64
	InUnknownProtos             uint64
	InUcastOctets               uint64
	InMulticastOctets           uint64
	InBroadcastOctets           uint64
	OutOctets                   uint64
	OutUcastPkts                uint64
	OutNUcastPkts               uint64
	OutDiscards                 uint64
	OutErrors                   uint64
	OutUcastOctets              uint64
	OutMulticastOctets          uint64
	OutBroadcastOctets          uint64
	OutQLen                     uint64
}

type mibIfTable2 struct {
	NumEntries uint32
	_          uint32
	Table      [1]mibIfRow2
}

func filetimeToUint64(ft windows.Filetime) uint64 {
	return (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
}

func readCPUSample() (cpuSample, bool) {
	var idle, kernel, user windows.Filetime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r1 == 0 {
		return cpuSample{}, false
	}
	idleU := filetimeToUint64(idle)
	kernelU := filetimeToUint64(kernel)
	userU := filetimeToUint64(user)
	var sysU uint64
	if kernelU >= idleU {
		sysU = kernelU - idleU
	}
	total := kernelU + userU
	return cpuSample{user: userU, sys: sysU, idle: idleU, total: total, valid: total > 0}, total > 0
}

func readLoad1() float64 { return 0 }

func readMemory() (total, used uint64) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 || ms.TotalPhys == 0 {
		return 0, 0
	}
	avail := ms.AvailPhys
	if avail > ms.TotalPhys {
		avail = ms.TotalPhys
	}
	return ms.TotalPhys, ms.TotalPhys - avail
}

func readDisk() (path string, total, used uint64) {
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	path = filepath.Clean(drive + `\`)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path, 0, 0
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return path, 0, 0
	}
	if totalFree > totalBytes {
		totalFree = totalBytes
	}
	return path, totalBytes, totalBytes - totalFree
}

func readProcessCount() int {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return 0
	}
	count := 1
	for windows.Process32Next(snap, &pe) == nil {
		count++
	}
	return count
}

func readHostUptimeSec() uint64 {
	r1, _, _ := procGetTickCount64.Call()
	return uint64(r1) / 1000
}

func readSelfRSS() uint64 {
	h := windows.CurrentProcess()
	var pmc processMemoryCounters
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := procGetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	)
	if r1 == 0 {
		return 0
	}
	return uint64(pmc.WorkingSetSize)
}

func readNetBytes() (rx, tx uint64, ok bool) {
	var table *mibIfTable2
	r1, _, _ := procGetIfTable2.Call(uintptr(unsafe.Pointer(&table)))
	if r1 != 0 || table == nil {
		return 0, 0, false
	}
	defer procFreeMibTable.Call(uintptr(unsafe.Pointer(table)))
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	const (
		ifTypeLoopback = 24
		ifOperStatusUp = 1
		flagHardwareIf = 0x01
		flagFilterIf   = 0x02
	)
	var hwRx, hwTx, allRx, allTx uint64
	var hasHW bool
	for i := range rows {
		r := &rows[i]
		if r.OperStatus != ifOperStatusUp || r.Type == ifTypeLoopback || (r.InterfaceAndOperStatusFlags&flagFilterIf) != 0 {
			continue
		}
		if (r.InterfaceAndOperStatusFlags & flagHardwareIf) != 0 {
			hwRx += r.InOctets
			hwTx += r.OutOctets
			hasHW = true
		}
		allRx += r.InOctets
		allTx += r.OutOctets
		ok = true
	}
	if hasHW {
		return hwRx, hwTx, true
	}
	return allRx, allTx, ok
}

func readOSName() string {
	return "Windows (Build " + strconv.Itoa(int(windows.RtlGetVersion().BuildNumber)) + ")"
}

type processorPowerInformation struct {
	Number           uint32
	MaxMhz           uint32
	CurrentMhz       uint32
	MhzLimit         uint32
	MaxIdleState     uint32
	CurrentIdleState uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

func readCPUFreqMHz() float64 {
	n := runtime.NumCPU()
	if n <= 0 {
		n = 1
	}
	infos := make([]processorPowerInformation, n)
	const infoLevelProcessorInformation = 11
	r1, _, _ := procCallNtPowerInfo.Call(
		uintptr(infoLevelProcessorInformation),
		0,
		0,
		uintptr(unsafe.Pointer(&infos[0])),
		uintptr(len(infos))*unsafe.Sizeof(infos[0]),
	)
	if r1 != 0 {
		return 0
	}
	var sum float64
	var cnt int
	for _, info := range infos {
		if info.CurrentMhz > 0 {
			sum += float64(info.CurrentMhz)
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

func procCPUTicksPerSec() float64 { return 10_000_000.0 } // FILETIME is 100ns units

func readRawProcesses() []rawProcSample {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}
	const processQueryLimitedInfo = 0x1000
	var out []rawProcSample
	for {
		pid := int32(pe.ProcessID)
		if pid > 0 {
			comm := windows.UTF16ToString(pe.ExeFile[:])
			s := rawProcSample{
				pid: pid, threads: int(pe.Threads),
				ppid: int32(pe.ParentProcessID),
				comm: comm,
			}
			if h, oerr := windows.OpenProcess(processQueryLimitedInfo, false, pe.ProcessID); oerr == nil {
				var createT, exitT, kernelT, userT windows.Filetime
				if windows.GetProcessTimes(h, &createT, &exitT, &kernelT, &userT) == nil {
					s.cpuTicks = filetimeToUint64(kernelT) + filetimeToUint64(userT)
				}
				var pmc processMemoryCounters
				pmc.CB = uint32(unsafe.Sizeof(pmc))
				if r1, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.CB)); r1 != 0 {
					s.rssBytes = uint64(pmc.WorkingSetSize)
				}
				var ioc ioCounters
				if r1, _, _ := procGetProcessIoCounters.Call(uintptr(h), uintptr(unsafe.Pointer(&ioc))); r1 != 0 {
					s.ioRead = ioc.ReadTransferCount
					s.ioWrite = ioc.WriteTransferCount
				}
				_ = windows.CloseHandle(h)
			}
			out = append(out, s)
		}
		if windows.Process32Next(snap, &pe) != nil {
			break
		}
	}
	return out
}
