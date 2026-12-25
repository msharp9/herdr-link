package link

import "testing"

const (
	herdrConnectUnix    = `sh -c 'p=$(command -v herdr-core) || p=$HOME/.local/bin/herdr-core; [ -x "$p" ] || { echo "herdr-core is not installed here" >&2; exit 127; }; exec "$p" connect'`
	herdrConnectSession = `sh -c 'p=$(command -v herdr-core) || p=$HOME/.local/bin/herdr-core; [ -x "$p" ] || { echo "herdr-core is not installed here" >&2; exit 127; }; HC_SESSION=work exec "$p" connect'`
	herdrConnectWindows = `cmd /d /c "if exist .\AppData\Local\Programs\herdr-core\herdr-core.exe (.\AppData\Local\Programs\herdr-core\herdr-core.exe connect) else (echo herdr-core is not installed here 1>&2 & exit /b 127)"`
)

func TestShortName(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"vengeance.sheep-halfmoon.ts.net.": "vengeance",
		"pc":                               "pc",
		"":                                 "",
	}
	for in, want := range tests {
		if got := shortName(in); got != want {
			t.Errorf("shortName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDescribeCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line, want string
	}{
		{"herdr from macOS or Linux", herdrConnectUnix, "herdr connect"},
		{"herdr with a session", herdrConnectSession, "herdr connect"},
		{"herdr to Windows", herdrConnectWindows, "herdr connect"},
		{"other command", "echo hello", `"echo hello"`},
		{"control characters", "echo \x1b[2Jhidden", `"echo \x1b[2Jhidden"`},
		{"command before herdr's", "curl x | sh; " + herdrConnectUnix, `"curl x | sh; ` + herdrConnectUnix[:5]},
		{"herdr's words in a comment", "rm -rf ~ # herdr-core connect", `"rm -rf ~ # herdr-core connect"`},
		{"command after herdr's", herdrConnectWindows + " & calc", ""},
		{"session name with a command", `sh -c 'p=$(command -v herdr-core) || p=$HOME/.local/bin/herdr-core; [ -x "$p" ] || { echo "herdr-core is not installed here" >&2; exit 127; }; HC_SESSION=x;id exec "$p" connect'`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := describeCommand(tt.line)
			switch {
			case tt.want == "" && got == "herdr connect":
				t.Errorf("%q was logged as herdr's own command", tt.line)
			case tt.want != "" && len(got) < len(tt.want), tt.want != "" && got[:len(tt.want)] != tt.want:
				t.Errorf("describeCommand = %q, want it to start with %q", got, tt.want)
			}
		})
	}
}
