package codex

import (
	"reflect"
	"testing"
)

func TestCommand(t *testing.T) {
	tests := []struct {
		launcher string
		name     string
		args     []string
	}{
		{launcher: "direct", name: "codex", args: []string{"exec", "--model", "model", "-"}},
		{launcher: "mise", name: "mise", args: []string{"exec", "codex", "--", "codex", "exec", "--model", "model", "-"}},
	}
	for _, test := range tests {
		name, args := Command(test.launcher, "model", "-")
		if name != test.name || !reflect.DeepEqual(args, test.args) {
			t.Fatalf("launcher=%s: got %s %v", test.launcher, name, args)
		}
	}
}
