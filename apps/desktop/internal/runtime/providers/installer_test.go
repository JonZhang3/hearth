package providers

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestProviderInstallerChild(t *testing.T) {
	marker := -1
	for i, arg := range os.Args {
		if arg == "provider-installer-child" {
			marker = i
			break
		}
	}
	if marker < 0 {
		return
	}
	mode := os.Args[marker+1]
	if mode == "parent" {
		binary, _ := os.Executable()
		child := exec.Command(binary, "-test.run=^TestProviderInstallerChild$", "--", "provider-installer-child", "descendant", os.Args[marker+2])
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Print("parent")
		os.Exit(0)
	}
	if mode == "descendant" {
		gate := os.Args[marker+2]
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(gate); err == nil {
				fmt.Print("late")
				_ = os.WriteFile(gate+".done", []byte("done"), 0600)
				os.Exit(0)
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = os.WriteFile(gate+".done", []byte("timeout"), 0600)
		os.Exit(2)
	}
	if mode == "timeout" {
		time.Sleep(5 * time.Second)
		os.Exit(0)
	}
	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(4)
	}
	if mode == "failure" {
		_, _ = os.Stdout.WriteString("not returned on failure")
		_, _ = os.Stderr.Write(body)
		os.Exit(7)
	}
	_, _ = os.Stdout.Write(body)
	os.Exit(0)
}
