//go:build !windows

package link

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeHerdrCore(t *testing.T, script string) (HerdrCLI, string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + calls + "\n" + script
	path := filepath.Join(dir, "herdr-core")
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return HerdrCLI{Program: path}, calls
}

func TestHerdrCLI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	herdr, calls := fakeHerdrCore(t, `case "$1 $2" in
"machine ls") echo '{"machines":[{"name":"pc","target":"\"/x\" dial pc","via":true}]}' ;;
"machine add") echo '{}' ;;
esac`)
	machines, err := herdr.Machines(ctx)
	if err != nil || len(machines) != 1 || machines[0].Name != "pc" || !machines[0].Via {
		t.Errorf("Machines = %+v, %v", machines, err)
	}
	if err := herdr.Add(ctx, "laptop", `"/x y/herdr-link" dial laptop`); err != nil {
		t.Fatal(err)
	}
	logged, _ := os.ReadFile(calls)
	if !strings.Contains(string(logged), `machine add --json --name laptop --via "/x y/herdr-link" dial laptop`) {
		t.Errorf("calls:\n%s", logged)
	}
	failing, _ := fakeHerdrCore(t, "echo 'machine unreachable' >&2; exit 1")
	if err := failing.Add(ctx, "pc", "x"); err == nil || !strings.Contains(err.Error(), "machine unreachable") {
		t.Errorf("a failed add: %v", err)
	}
	if _, err := failing.Machines(ctx); err == nil {
		t.Error("a failed machine ls was accepted")
	}
	garbled, _ := fakeHerdrCore(t, "echo oops")
	if _, err := garbled.Machines(ctx); err == nil {
		t.Error("output that isn't JSON was accepted")
	}
}
