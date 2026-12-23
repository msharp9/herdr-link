package link

import (
	"errors"
	"fmt"
	"strconv"
)

// DefaultPort is the TCP port the link uses when none is set.
const DefaultPort = 2222

// PortEnv names the environment variable that sets the port.
const PortEnv = "HERDR_LINK_PORT"

const (
	sshPort = 22
	maxPort = 65535
)

// ParsePort reads a port setting: empty means [DefaultPort]. Port 22 is refused, because it
// belongs to the computer's own SSH server.
func ParsePort(setting string) (int, error) {
	if setting == "" {
		return DefaultPort, nil
	}
	port, err := strconv.Atoi(setting)
	switch {
	case err != nil || port < 1 || port > maxPort:
		return 0, fmt.Errorf("port %q is not a TCP port", setting)
	case port == sshPort:
		return 0, errors.New("port 22 belongs to the computer's own SSH server; choose another")
	}
	return port, nil
}
