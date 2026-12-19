//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"strings"
)

func showMessageBox(title, text string, isError bool) {
	prefix := "INFO"
	if isError {
		prefix = "ERROR"
	}
	fmt.Printf("[%s] %s: %s\n", prefix, title, text)
}

func runHiddenCmd(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func startDetachedCmd(name string, args ...string) error {
	return exec.Command(name, args...).Start()
}

func runElevatedInstaller(exePath, params string) error {
	return fmt.Errorf("elevación UAC solo disponible en Windows (%s %s)", exePath, params)
}

func showWarningBox(title, text string) {
	fmt.Printf("[WARN] %s: %s\n", title, text)
}

func verifyAuthenticode(exePath string) error {
	return fmt.Errorf("verificación Authenticode solo disponible en Windows (%s)", exePath)
}
