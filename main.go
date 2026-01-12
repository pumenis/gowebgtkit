package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	webview "github.com/webview/webview_go"
)

type SubprocessManager struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	cmd    *exec.Cmd
	pid    int
}

func saveJSON(jsonStr, defaultName string) {
	cmd := exec.Command("zenity",
		"--file-selection",
		"--save",
		"--confirm-overwrite",
		"--title", "Save JSON",
		"--file-filter", "JSON files | *.json",
		"--filename="+defaultName,
	)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return // Cancelled or error
	}

	path := strings.TrimSpace(string(out))
	os.WriteFile(path, []byte(jsonStr), 0o644)
}

var manager *SubprocessManager

func CheckPortAvailable(port string) (bool, error) {
	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return false, fmt.Errorf("cannot listen on port %s: %w", port, err)
	}
	listener.Close()
	return true, nil
}

func startAnkorNonBlocking(portNum int, config string) (*SubprocessManager, error) {
	ctx, cancel := context.WithCancel(context.Background())

	rest := []string{"-port", strconv.Itoa(portNum)}
	if config != "" {
		rest = append(rest, "-config", config)
	}

	cmd := exec.CommandContext(ctx, "ankor", rest...)

	// Don't access cmd.Process.Pid here—it's not set yet
	fmt.Println("Starting ankor (non-blocking)...")

	wg := sync.WaitGroup{}
	wg.Add(1)

	go func() {
		defer wg.Done()

		err := cmd.Run()
		if err != nil {
			if ctx.Err() == context.Canceled {
				fmt.Println("Ankor was terminated (context cancelled)")
			} else {
				fmt.Printf("Ankor failed: %v\n", err)
			}
		} else {
			fmt.Println("Ankor exited normally")
		}
	}()

	// Wait a moment for the process to start and get PID
	time.Sleep(100 * time.Millisecond)
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
		fmt.Printf("Ankor started with PID: %d\n", pid)
	} else {
		fmt.Println("Could not determine Ankor PID")
	}

	return &SubprocessManager{
		ctx:    ctx,
		cancel: cancel,
		wg:     wg,
		cmd:    cmd,
		pid:    pid,
	}, nil
}

func stopAnkor(mgr *SubprocessManager) {
	if mgr == nil {
		return
	}

	if mgr.cancel != nil {
		mgr.cancel()
	}

	done := make(chan struct{})
	go func() {
		mgr.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		fmt.Println("Ankor stopped gracefully.")
	case <-time.After(3 * time.Second):
		fmt.Println("Timeout: Force-killing Ankor...")
		if mgr.cmd.Process != nil {
			err := mgr.cmd.Process.Kill()
			if err != nil {
				fmt.Printf("Failed to kill process: %v\n", err)
			} else {
				fmt.Println("Ankor forcefully killed.")
			}
		}
	}
}

func setupSignalHandler(mgr *SubprocessManager) {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigChan
		fmt.Println("Received interrupt, shutting down...")
		stopAnkor(mgr)
		os.Exit(0)
	}()
}

func main() {
	portStr := ""
	flag.StringVar(&portStr, "port", "8008", "Port to run the server on (1-65535)")
	path := ""
	flag.StringVar(&path, "path", "/", "Path of url")
	config := ""
	flag.StringVar(&config, "config", "", "Path to config file")
	flag.Parse()

	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		fmt.Println("Invalid port number")
		return
	}

	maxRetries := 100
	for range maxRetries {
		available, err := CheckPortAvailable(strconv.Itoa(portNum))
		if err != nil || !available {
			fmt.Printf("Port %d in use: %v\n", portNum, err)
			portNum++
			if portNum > 65535 {
				fmt.Println("No available port in range 1-65535")
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		fmt.Printf("Using port %d\n", portNum)
		break
	}

	manager, err = startAnkorNonBlocking(portNum, config)
	if err != nil {
		fmt.Printf("Failed to start Ankor: %v\n", err)
		return
	}

	setupSignalHandler(manager)

	w := webview.New(true)
	if w == nil {
		fmt.Println("Failed to create WebView")
		stopAnkor(manager)
		return
	}
	defer w.Destroy()

	w.SetTitle("Basic Example")
	w.SetSize(480, 320, webview.HintNone)
	w.Navigate("http://localhost:" + strconv.Itoa(portNum) + path)
	w.Bind("goSaveJSON", saveJSON)
	w.Run()

	stopAnkor(manager)
	fmt.Println("Application exited gracefully.")
}
