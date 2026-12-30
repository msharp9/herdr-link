package link

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"unicode/utf16"
)

var wslDistroName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

const wslCoreProbe = `command -v herdr-core >/dev/null || [ -x "$HOME/.local/bin/herdr-core" ]`

// ValidWSLDistro reports whether a distribution name can be sent as one Windows command argument.
func ValidWSLDistro(name string) bool {
	return wslDistroName.MatchString(name)
}

// WSLCommand prepares a Linux command for a Windows link. Validate distro with [ValidWSLDistro].
func WSLCommand(distro, line string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(line))
	return fmt.Sprintf(`wsl.exe -d %s --cd ~ -e /bin/sh -c "line=$(echo %s | base64 -d && echo .) || exit; exec /bin/sh -c \"${line%%.}\""`, distro, encoded)
}

// WSL checks for Linux cores in running distributions on Windows and on connected Windows peers.
type WSL struct {
	Client Client
	local  func(context.Context, ...string) ([]byte, error)
}

// List returns running distribution names on host. An empty host selects this Windows computer.
func (w WSL) List(ctx context.Context, host string) ([]string, error) {
	args := []string{"--list", "--running", "--quiet"}
	output, err := w.run(ctx, host, "wsl.exe "+strings.Join(args, " "), args...)
	return parseWSLDistros(output), err
}

// HasCore checks whether the distro has a Linux herdr-core, without starting the core.
func (w WSL) HasCore(ctx context.Context, host, distro string) bool {
	if !ValidWSLDistro(distro) {
		return false
	}
	args := []string{"-d", distro, "--cd", "~", "-e", "/bin/sh", "-c", wslCoreProbe + " && printf ready"}
	output, err := w.run(ctx, host, WSLCommand(distro, args[len(args)-1]), args...)
	return err == nil && string(output) == "ready"
}

func (w WSL) run(ctx context.Context, host, line string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, tailscaleTimeout)
	defer cancel()
	if host == "" {
		run := w.local
		if run == nil {
			run = runWSLLocal
		}
		output, err := run(ctx, args...)
		var exit *exec.ExitError
		if errors.Is(err, exec.ErrNotFound) || errors.As(err, &exit) {
			return nil, nil
		}
		return output, err
	}
	var output bytes.Buffer
	status, err := w.Client.Run(ctx, host, line, strings.NewReader(""), &output, io.Discard)
	if status != 0 || err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func runWSLLocal(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "wsl.exe", args...).Output()
}

func parseWSLDistros(output []byte) []string {
	if bytes.IndexByte(output, 0) >= 0 || bytes.HasPrefix(output, []byte{0xff, 0xfe}) {
		output = bytes.TrimPrefix(output, []byte{0xff, 0xfe})
		units := make([]uint16, len(output)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(output[2*i:])
		}
		output = []byte(string(utf16.Decode(units)))
	}
	var distros []string
	for line := range strings.SplitSeq(string(output), "\n") {
		name := strings.TrimSpace(line)
		if ValidWSLDistro(name) {
			distros = append(distros, name)
		}
	}
	return distros
}
