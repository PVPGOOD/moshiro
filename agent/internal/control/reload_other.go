//go:build windows

package control

import "context"

func watchReloadSignal(_ context.Context, _ func()) {}
