//go:build !windows

package main

import (
	"context"
	"errors"
)

func runService(func(context.Context) error) error {
	return errors.New("所选托管模式仅支持 Windows")
}

func serviceCredential(_ bool) (string, error) {
	return "", errors.New("所选托管模式仅支持 Windows")
}
