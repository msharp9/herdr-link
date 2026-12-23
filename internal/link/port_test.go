package link_test

import (
	"fmt"
	"testing"

	"github.com/msharp9/herdr-link/internal/link"
)

func ExampleParsePort() {
	port, _ := link.ParsePort("")
	fmt.Println(port)
	_, err := link.ParsePort("22")
	fmt.Println(err)
	// Output:
	// 2222
	// port 22 belongs to the computer's own SSH server; choose another
}

func TestParsePort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		setting string
		want    int
		ok      bool
	}{
		{"", link.DefaultPort, true},
		{"2200", 2200, true},
		{"65535", 65535, true},
		{"22", 0, false},
		{"0", 0, false},
		{"65536", 0, false},
		{"ssh", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.setting, func(t *testing.T) {
			t.Parallel()
			got, err := link.ParsePort(tt.setting)
			if (err == nil) != tt.ok || got != tt.want {
				t.Errorf("ParsePort(%q) = %d, %v; want %d, ok=%v", tt.setting, got, err, tt.want, tt.ok)
			}
		})
	}
}
