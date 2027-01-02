//go:build !linux && !windows && !darwin

package telemetry

import "time"

func readVirtType() string                                    { return "" }
func readCPUStaticInfo() (model string, baseMHz float64)      { return "", 0 }
func readPSI() (cpuS10, memS10, memF10, ioS10, ioF10 float64) { return 0, 0, 0, 0, 0 }
func readSwapInfo() (total, used uint64)                      { return 0, 0 }
func readVMStat() rawVMStat                                   { return rawVMStat{at: time.Now()} }
func resolveRootBlockDev() string                             { return "" }
func readDiskStats(string) rawDiskStat                        { return rawDiskStat{at: time.Now()} }
