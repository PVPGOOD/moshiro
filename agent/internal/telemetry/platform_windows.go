package telemetry

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() { samplePlatform = sampleWindows; commandLine = windowsCommand }

func windowsCommand(pid int32) string {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var b [32776]uint16
	var size uint32
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&b[0]), uint32(unsafe.Sizeof(b)), &size) != nil {
		return ""
	}
	offset := int(unsafe.Sizeof(windows.NTUnicodeString{})) / 2
	end := offset + int(b[0])/2
	if end > len(b) || uint32(end*2) > size {
		return ""
	}
	args, e := windows.DecomposeCommandLine(windows.UTF16ToString(b[offset:end]))
	if e != nil || len(args) == 0 {
		return ""
	}
	return commandSummary(filepath.Base(args[0]), args[1:])
}

const windowsStats = `
$ErrorActionPreference='SilentlyContinue'
$r=@{}
$d=Get-CimInstance Win32_PerfRawData_PerfDisk_PhysicalDisk -Filter "Name='_Total'"
if($d){$r.Read=$d.DiskReadBytesPersec;$r.Write=$d.DiskWriteBytesPersec;$r.Reads=$d.DiskReadsPersec;$r.Writes=$d.DiskWritesPersec}
$p=Get-CimInstance Win32_PageFileUsage
if($p){$r.PageTotal=($p|Measure-Object AllocatedBaseSize -Sum).Sum * 1MB;$r.PageUsed=($p|Measure-Object CurrentUsage -Sum).Sum * 1MB}
$r.Queue=(Get-CimInstance Win32_PerfRawData_PerfOS_System).ProcessorQueueLength
$m=Get-CimInstance Win32_PerfRawData_PerfOS_Memory
if($m.CommitLimit -gt 0 -and $null -ne $m.CommittedBytes){$r.Commit=[math]::Round(100.0*$m.CommittedBytes/$m.CommitLimit,1)}
$v4=(Get-CimInstance Win32_PerfRawData_Tcpip_TCPv4).ConnectionsEstablished
$v6=(Get-CimInstance Win32_PerfRawData_Tcpip_TCPv6).ConnectionsEstablished
if($null -ne $v4 -and $null -ne $v6){$r.TCP=$v4+$v6}
foreach($ns in 'root/LibreHardwareMonitor','root/OpenHardwareMonitor'){
 $s=Get-CimInstance -Namespace $ns -ClassName Sensor -Filter "SensorType='Temperature'" | Where-Object { $_.Name -match '^CPU (Package|Core|Tctl)' } | Sort-Object Value -Descending | Select-Object -First 1
 if($s){$r.Temp=$s.Value;break}
}
$r|ConvertTo-Json -Compress`

func sampleWindows(ctx context.Context, _ bool) platformData {
	dir, e := windows.GetSystemDirectory()
	if e != nil {
		return platformData{}
	}
	b, e := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", windowsStats).Output()
	var r struct {
		platformData
		Read, Write, Reads, Writes *uint64
	}
	if e != nil || json.Unmarshal(b, &r) != nil {
		return platformData{}
	}
	if r.Read != nil && r.Write != nil && r.Reads != nil && r.Writes != nil {
		r.disk = rawDiskStat{valid: true, at: time.Now(), readSec: *r.Read / 512, writeSec: *r.Write / 512, reads: *r.Reads, writes: *r.Writes}
	}
	return r.platformData
}
