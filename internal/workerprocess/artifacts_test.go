package workerprocess

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hegel.dev/go/hegel"
)

func TestGitHubOutputValueCannotInjectAnotherOutput(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		value := hegel.Draw(ht, hegel.Text().MaxSize(100))

		path := filepath.Join(t.TempDir(), "outputs")
		if err := AppendGitHubOutputs(path, map[string]string{"value": value}); err != nil {
			ht.Fatalf("append GitHub output: %v", err)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			ht.Fatalf("read GitHub output: %v", err)
		}

		if strings.Count(string(data), "\n") != 1 || strings.Contains(string(data), "\r") {
			ht.Fatal("output value injected a raw line break")
		}

		encoded := strings.TrimSuffix(strings.TrimPrefix(string(data), "value="), "\n")

		decoded := strings.NewReplacer("%0A", "\n", "%0D", "\r", "%25", "%").Replace(encoded)
		if decoded != value {
			ht.Fatal("output escaping did not round trip")
		}
	})
}
