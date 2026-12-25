package link

import (
	"regexp"
	"strconv"
	"strings"
)

var herdrConnect = []*regexp.Regexp{
	regexp.MustCompile(`^sh -c 'p=\$\(command -v herdr-core\) \|\| p=\$HOME/\.local/bin/herdr-core; \[ -x "\$p" \] \|\| \{ echo "herdr-core is not installed here" >&2; exit 127; \}; (HC_SESSION=[A-Za-z0-9._-]+ )?exec "\$p" connect'$`),
	regexp.MustCompile(`^cmd /d /c "if exist \.\\AppData\\Local\\Programs\\herdr-core\\herdr-core\.exe \(\.\\AppData\\Local\\Programs\\herdr-core\\herdr-core\.exe connect\) else \(echo herdr-core is not installed here 1>&2 & exit /b 127\)"$`),
}

func shortName(dnsName string) string {
	short, _, _ := strings.Cut(dnsName, ".")
	if short == "" {
		return dnsName
	}
	return short
}

// describeCommand names herdr's own connect command, matched in full, and quotes anything else
// whole, so a command can't pass for herdr's in the log or hide behind control characters.
func describeCommand(line string) string {
	for _, pattern := range herdrConnect {
		if pattern.MatchString(line) {
			return "herdr connect"
		}
	}
	return strconv.Quote(line)
}
