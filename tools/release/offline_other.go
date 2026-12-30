//go:build !linux

package main

import "fmt"

func offlineExec([]string) error {
	return fmt.Errorf("offline-exec is supported on Linux")
}
