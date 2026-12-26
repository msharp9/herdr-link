// Command herdr-link connects your computers' herdr-cores over Tailscale, without SSH keys.
//
//	herdr-link serve [--port N] [--log FILE] [--no-discover]
//	                                          accept your other devices on this computer's Tailscale address
//	herdr-link dial [--port N] HOST CMD       run CMD on another computer (for hc machine add --via)
//	herdr-link version                        print the version
//
// The port defaults to 2222, or HERDR_LINK_PORT. Port 22 is refused. serve logs to standard error,
// or appends to FILE: past 10 MiB it moves to FILE.old and a new one starts. Unless --no-discover is
// given, serve also adds your other computers running the link to herdr, every few minutes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/msharp9/herdr-link/internal/link"
)

var errUsage = errors.New("usage: herdr-link serve [--port N] [--log FILE] [--no-discover] | herdr-link dial [--port N] HOST COMMAND | herdr-link version")

var version = "dev"

const (
	discoverEvery = 2 * time.Minute
	discoverAfter = 15 * time.Second
	probeTimeout  = 30 * time.Second
)

type environment struct {
	portSetting string
	configDir   func() (string, error)
	tailscale   link.Tailscale
	herdr       func() (link.Herdr, error)
	discoverIn  time.Duration
	executable  func() (string, error)
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
}

func main() {
	os.Exit(execute(os.Args[1:], os.Stderr))
}

func execute(args []string, stderr io.Writer) int {
	ctx := context.Background()
	if len(args) > 0 && args[0] == "serve" {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	status, err := run(ctx, args, environment{
		portSetting: os.Getenv(link.PortEnv),
		configDir:   os.UserConfigDir,
		tailscale:   link.CLI{},
		herdr:       installedHerdr,
		discoverIn:  discoverAfter,
		executable:  os.Executable,
		stdin:       os.Stdin,
		stdout:      os.Stdout,
		stderr:      stderr,
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		_, _ = fmt.Fprintln(stderr, "herdr-link:", err)
		return 1
	}
	return status
}

func run(ctx context.Context, args []string, env environment) (int, error) {
	if len(args) == 0 {
		return 0, errUsage
	}
	if len(args) == 1 && args[0] == "version" {
		_, err := fmt.Fprintln(env.stdout, version)
		return 0, err
	}
	flags := flag.NewFlagSet("herdr-link "+args[0], flag.ContinueOnError)
	flags.SetOutput(env.stderr)
	port := flags.String("port", env.portSetting, fmt.Sprintf("TCP port of the link (default %d, or $%s)", link.DefaultPort, link.PortEnv))
	logPath := flags.String("log", "", "append serve's log to FILE")
	noDiscover := flags.Bool("no-discover", false, "don't add your other computers to herdr")
	if err := flags.Parse(args[1:]); err != nil {
		return 0, errUsage
	}
	rest := flags.Args()
	command := args[0]
	if (command != "serve" || len(rest) != 0) && (command != "dial" || len(rest) != 2 || *logPath != "" || *noDiscover) {
		return 0, errUsage
	}
	linkPort, err := link.ParsePort(*port)
	if err != nil {
		return 0, err
	}
	base, err := env.configDir()
	if err != nil {
		return 0, err
	}
	configDir := filepath.Join(base, "herdr-link")
	if command == "serve" {
		logs := env.stderr
		if *logPath != "" {
			file, err := link.OpenLog(*logPath)
			if err != nil {
				return 0, err
			}
			defer func() { _ = file.Close() }()
			logs = file
		}
		logger := log.New(logs, "", log.LstdFlags)
		if !*noDiscover {
			startDiscovery(ctx, env, configDir, linkPort, logger)
		}
		server := link.Server{Tailscale: env.tailscale, ConfigDir: configDir, Port: linkPort, Log: logger}
		return 0, server.Run(ctx)
	}
	client := link.Client{Tailscale: env.tailscale, ConfigDir: configDir, Port: linkPort}
	return client.Run(ctx, rest[0], rest[1], env.stdin, env.stdout, env.stderr)
}

func startDiscovery(ctx context.Context, env environment, configDir string, port int, logger *log.Logger) {
	herdr, err := env.herdr()
	if err != nil {
		logger.Printf("discovery off: %v", err)
		return
	}
	self, err := env.executable()
	if err != nil {
		logger.Printf("discovery off: %v", err)
		return
	}
	client := link.Client{Tailscale: env.tailscale, ConfigDir: configDir, Port: port}
	discoverer := &link.Discoverer{
		Tailscale: env.tailscale,
		Herdr:     herdr,
		Link:      self,
		GOOS:      runtime.GOOS,
		Port:      port,
		StatePath: filepath.Join(configDir, "discovered.json"),
		Log:       logger,
		Probe: func(ctx context.Context, name string) error {
			ctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			status, err := client.Run(ctx, name, "exit 0", strings.NewReader(""), io.Discard, io.Discard)
			if err == nil && status != 0 {
				err = fmt.Errorf("exit status %d", status)
			}
			return err
		},
	}
	go discoverer.Run(ctx, env.discoverIn, discoverEvery)
}

func installedHerdr() (link.Herdr, error) {
	home, _ := os.UserHomeDir()
	program, err := link.FindHerdrCore(runtime.GOOS, home, os.Getenv("LOCALAPPDATA"), exec.LookPath, func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	})
	return link.HerdrCLI{Program: program}, err
}
