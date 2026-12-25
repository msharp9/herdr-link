package link

import "testing"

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
	long := "echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name, line, want string
	}{
		{"herdr from macOS or Linux", `sh -c 'p=$(command -v herdr-core) || p=$HOME/.local/bin/herdr-core; [ -x "$p" ] || { echo "herdr-core is not installed here" >&2; exit 127; }; exec "$p" connect'`, "herdr connect"},
		{"herdr to Windows", `cmd /d /c "if exist .\AppData\Local\Programs\herdr-core\herdr-core.exe (.\AppData\Local\Programs\herdr-core\herdr-core.exe connect) else (echo herdr-core is not installed here 1>&2 & exit /b 127)"`, "herdr connect"},
		{"herdr checks the version", "herdr-core --version", "herdr version"},
		{"other command", "echo  hello\n  there", "echo hello there"},
		{"long command", long, long[:maxCommandInLog] + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := describeCommand(tt.line); got != tt.want {
				t.Errorf("describeCommand = %q, want %q", got, tt.want)
			}
		})
	}
}
