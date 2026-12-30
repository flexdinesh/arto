package main

import "errors"

func runNotificationHelper(_ installation, _ []string) error {
	return errors.New("the Arto user service owns Linux notifications")
}
