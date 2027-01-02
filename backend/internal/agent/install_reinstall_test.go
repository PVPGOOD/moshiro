package agent

import (
	"os/exec"
	"strings"
	"testing"
)

func installerPart(t *testing.T, script, from, to string) string {
	t.Helper()
	_, body, ok := strings.Cut(script, from)
	part, _, end := strings.Cut(body, to)
	if !ok || !end {
		t.Fatal("installer section missing", from, to)
	}
	return from + part
}

func TestWindowsReinstall(t *testing.T) {
	ps := RenderPowerShellScript("https://example.com", "mst_test")
	if strings.Contains(ps, "Copy-Item -LiteralPath $ExtractedExe -Destination $AgentExe") ||
		!strings.Contains(ps, "Stop-Agent\n    Install-AgentBinary $Stage $Backup") {
		t.Fatal("unsafe in-place overwrite")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh unavailable")
	}
	script := "$ErrorActionPreference='Stop'\n" + installerPart(t, ps, "function Get-InstalledAgent", "function Start-Agent") + `
$AgentExe = Join-Path (Get-Location) 'moshiro-agent.exe'
$GlobalInstall = $false
$TaskName = 'test'
$script:waits = 0
$script:stopped = 0
$script:killed = 0
function Get-ScheduledTask { @{ State = if ($script:waits -lt 2) {'Running'} else {'Ready'} } }
function Stop-ScheduledTask { $script:stopped++ }
function Start-Sleep { $script:waits++ }
function Get-Process {
  @{ Path = 'other/moshiro-agent.exe'; HasExited = $false }
  if ($script:killed -eq 0) { @{ Path = $AgentExe; HasExited = $false } }
}
function Stop-Process($InputObject) {
  if ($InputObject.Path -ne $AgentExe -or $script:waits -lt 20) { throw 'wrong target or premature stop' }
  $script:killed++
}
Stop-Agent
if ($script:killed -ne 1 -or $script:stopped -ne 1) {throw 'stale process not handled'}
$Stage = "$AgentExe.new"
$Backup = "$AgentExe.bak"
[IO.File]::WriteAllText($AgentExe,'old')
[IO.File]::WriteAllText($Stage,'new')
Install-AgentBinary $Stage $Backup
if ([IO.File]::ReadAllText($AgentExe) -ne 'new') {throw 'replacement failed'}
Install-AgentBinary $Backup $Stage
if ([IO.File]::ReadAllText($AgentExe) -ne 'old') {throw 'rollback failed'}
function Get-ScheduledTask { @{ State = 'Running' } }
try { Stop-Agent; throw 'missing timeout' } catch { if ($_.Exception.Message -notlike '旧 Agent*') {throw} }
exit 0
`
	cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestLaunchdReinstall(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	script := installerPart(t, shellInstaller, "start_agent()", "verify_agent()") + `
set -eu
MANAGER=launchd
DOMAIN=mock
LABEL=test
UNIT=test
waits=0
sleep() { waits=$((waits+1)); }
launchctl() {
 case "$1" in
 print) [ "$waits" -lt 2 ] ;;
 bootout|enable) return 0 ;;
 bootstrap) [ "$waits" -eq 2 ] ;;
 *) return 1 ;;
 esac
}
start_agent
waits=0
launchctl() { case "$1" in print|bootout) return 0 ;; *) exit 2 ;; esac; }
if start_agent; then exit 1; fi
test "$waits" -lt 15
`
	cmd := exec.Command(sh, "-c", script)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestUnixReinstallCleanup(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	script := installerPart(t, shellInstaller, "cleanup()", "trap cleanup EXIT") + `
set -eu
WORK_DIR=''
REPORTED_TERMINAL=1
KEEP_BACKUP=0
BIN_PATH=agent
BAK_PATH=old
RESTORE_BINARY=1
echo old >old
echo new >agent
(false || cleanup)
test "$(cat agent)" = old
test ! -f old
RESTORE_BINARY=0
echo backup >old
echo new >agent
cleanup
test ! -f old
test "$(cat agent)" = new
`
	cmd := exec.Command(sh, "-c", script)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestProxyPersistence(t *testing.T) {
	sh := RenderShellScript("https://example.com", "mst_test")
	ps := RenderPowerShellScript("https://example.com", "mst_test")
	for _, want := range []string{"curl --proxy", `enroll -backend "$BACKEND"$PROXY_ARG`, `ExecStart="$BIN_PATH" -backend "$BACKEND" -credential-file "$SECRET"$PROXY_ARG`, `command_args="-backend $BACKEND -credential-file $SECRET$PROXY_ARG $MIRROR_ARG"`, `procd_set_param command "$BIN_PATH" -backend "$BACKEND" -credential-file "$SECRET"$PROXY_ARG`, "<string>-backend-proxy=$PROXY</string>"} {
		if !strings.Contains(sh, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, want := range []string{"Invoke-WebRequest @ProxyOptions", "Invoke-RestMethod @ProxyOptions", "$ImagePath += $ProxyArg", "-f $Backend) + $ProxyArg + $MirrorArg", "enroll -backend $Backend @EnrollProxy"} {
		if !strings.Contains(ps, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestServiceMirrorArguments(t *testing.T) {
	sh := RenderShellScriptWithMirror("https://example.com", "mst_test", "https://mirror.example.com/")
	ps := RenderPowerShellScriptWithMirror("https://example.com", "mst_test", "https://mirror.example.com/")
	if strings.Count(sh, "$MIRROR_ARG") != 4 || strings.Count(ps, "+ $MirrorArg") != 2 {
		t.Fatal("missing service arguments")
	}
}
