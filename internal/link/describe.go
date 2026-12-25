package link

import (
	"strings"
	"unicode/utf8"
)

const maxCommandInLog = 80

func shortName(dnsName string) string {
	short, _, _ := strings.Cut(dnsName, ".")
	if short == "" {
		return dnsName
	}
	return short
}

func describeCommand(line string) string {
	if strings.Contains(line, "herdr-core") {
		for _, command := range []string{"connect", "--version", "server"} {
			if strings.Contains(line, "herdr-core "+command) || strings.Contains(line, `herdr-core.exe `+command) || strings.Contains(line, `"$p" `+command) {
				return "herdr " + strings.TrimPrefix(command, "--")
			}
		}
	}
	line = strings.Join(strings.Fields(line), " ")
	if utf8.RuneCountInString(line) <= maxCommandInLog {
		return line
	}
	runes := []rune(line)
	return string(runes[:maxCommandInLog]) + "…"
}
