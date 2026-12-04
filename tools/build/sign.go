package main

import (
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"tailscale.com/util/winutil/authenticode"
)

// Smart App Control and App Control for Business check the signature of every
// EXE Windows starts, not just the one users double-click: an unsigned service,
// or the updater that Task Scheduler runs, is blocked even when the GUI is
// signed. So -sign signs every PE file we ship: the GUI, the service and CLI
// built from Tailscale, and install.extraFiles that aren't signed yet.

// signedDir keeps each signed file, keyed by its unsigned contents and the
// -sign command. Every signature has a new timestamp, so signing an unchanged
// tailscaled again would change its SHA-256, and a GUI update restarts the
// service whenever that changes.
var signedDir = filepath.Join(workDir, "signed")

func signing() bool { return *signCmd != "" }

// signFile signs the PE file at path in place with the -sign command, or
// reuses the result of signing the same file before.
func signFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	h.Write(b)
	h.Write([]byte("\x00" + *signCmd))
	cached := filepath.Join(signedDir, hex.EncodeToString(h.Sum(nil))[:32]+"-"+filepath.Base(path))
	if c, err := os.ReadFile(cached); err == nil {
		step("沿用之前簽好的 %s", filepath.Base(path))
		return os.WriteFile(path, c, 0o644)
	}

	step("簽章 %s", path)
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: fmt.Sprintf(`/c %s "%s"`, *signCmd, path)}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("簽章 %s：%w", path, err)
	}
	subject, _, err := authenticode.QueryCertSubject(path)
	if err != nil {
		return fmt.Errorf("簽章指令執行完了，但 %s 沒有簽章：%w", path, err)
	}
	log.Printf("    簽章者：%s", subject)

	signed, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(signedDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(cached, signed, 0o644)
}

// signedExtra returns the install.extraFiles entry at path ready to bundle: a
// signed copy in dir when it is an unsigned EXE or DLL, otherwise path itself.
func signedExtra(path, dir string) (string, error) {
	if !isPE(path) {
		return path, nil
	}
	subject, _, err := authenticode.QueryCertSubject(path)
	if err == nil {
		step("%s 已經有簽章（%s），保留原本的", filepath.Base(path), subject)
		return path, nil
	}
	if !errors.Is(err, authenticode.ErrSigNotFound) {
		return "", fmt.Errorf("讀取 %s 的簽章：%w", path, err)
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, filepath.Base(path))
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		return "", err
	}
	return dst, signFile(dst)
}

func isPE(path string) bool {
	f, err := pe.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}
