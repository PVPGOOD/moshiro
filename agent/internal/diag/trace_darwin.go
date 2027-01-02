package diag

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"
)

func executeTrace(ctx context.Context, ip net.IP, proto string, port, maxHops, queries int) (*TraceResult, error) {
	return executeTraceStream(ctx, ip, proto, port, maxHops, queries, nil)
}

func executeTraceStream(ctx context.Context, ip net.IP, proto string, port, maxHops, queries int, emit func(TraceHop)) (*TraceResult, error) {
	tool := "/usr/sbin/traceroute"
	if ip.To4() == nil {
		tool += "6"
	}
	args := []string{"-n", "-q", strconv.Itoa(queries), "-m", strconv.Itoa(maxHops), "-w", "1"}
	switch proto {
	case "icmp":
		args = append(args, "-I")
	case "tcp":
		return nil, errors.New("macOS 系统路由追踪仅支持 UDP 和 ICMP")
	default:
		proto = "udp"
		if port > 0 {
			args = append(args, "-p", strconv.Itoa(port))
		}
	}
	cmd := exec.CommandContext(ctx, tool, append(args, ip.String())...)
	cmd.Env = []string{"LC_ALL=C"}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	result := &TraceResult{ProtocolUsed: proto, MaxHops: maxHops}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		ttl, err := strconv.Atoi(fields[0])
		if err != nil || ttl < 1 || ttl > maxHops {
			continue
		}
		var samples []hopSample
		var address string
		for i := 1; i < len(fields); i++ {
			if peer := net.ParseIP(fields[i]); peer != nil {
				address = peer.String()
				continue
			}
			if address != "" && i+1 < len(fields) && fields[i+1] == "ms" {
				if ms, err := strconv.ParseFloat(fields[i], 64); err == nil {
					samples = append(samples, hopSample{IP: address, RTT: ms})
					if ip.String() == address {
						result.Reached = true
					}
				}
			}
		}
		hop := finalizeHopMulti(ttl, queries, samples)
		result.Hops = append(result.Hops, hop)
		if emit != nil {
			emit(hop)
		}
	}
	if scanner.Err() != nil {
		_ = stdout.Close()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scanner.Err() != nil {
		return nil, scanner.Err()
	}
	if err != nil {
		return nil, err
	}
	result.TotalHops = len(result.Hops)
	return result, nil
}
